// Package model joins the sources into tickets and decides each ticket's tone
// and next step.
package model

import (
	"cmp"
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Vikl5/rex-nest/internal/config"
	"github.com/Vikl5/rex-nest/internal/hosts"
	"github.com/Vikl5/rex-nest/internal/sources"
	"github.com/Vikl5/rex-nest/internal/trackers"
	"github.com/Vikl5/rex-nest/internal/util"
)

// Tone is where a ticket stands: who has to act on it, if anyone.
type Tone string

// The tones, most urgent first.
const (
	ToneYou     Tone = "you"     // needs you
	ToneBroken  Tone = "broken"  // failing checks or conflicts
	ToneReady   Tone = "ready"   // ready to merge
	ToneBusy    Tone = "busy"    // an agent is working on it
	ToneWaiting Tone = "waiting" // waiting for someone else
	ToneIdle    Tone = "idle"    // nothing is moving
	ToneDone    Tone = "done"
)

// toneOrder sorts the tickets, most urgent first.
var toneOrder = []Tone{ToneYou, ToneBroken, ToneReady, ToneBusy, ToneWaiting, ToneIdle, ToneDone}

var toneLabel = map[Tone]string{
	ToneYou: "NEEDS YOU", ToneBroken: "BROKEN", ToneReady: "READY", ToneBusy: "IN PROGRESS",
	ToneWaiting: "WAITING", ToneIdle: "IDLE", ToneDone: "DONE",
}

// TicketIssue is the tracker's view of a ticket plus its phase.
type TicketIssue struct {
	trackers.Issue
	Phase string `json:"phase"`
}

// Ticket is everything known about one ticket key: its PRs, worktrees and
// agents, the tracker's issue, and what to do next.
type Ticket struct {
	Key       string              `json:"key"`
	Title     string              `json:"title"`
	PRs       []*hosts.PR         `json:"prs"`
	Worktrees []*sources.Worktree `json:"worktrees"`
	Agents    []*sources.Agent    `json:"agents"`
	URL       *string             `json:"url"`
	Issue     *TicketIssue        `json:"issue"`
	Tone      Tone                `json:"tone"`
	Next      string              `json:"next"`
	Short     string              `json:"short"`
}

// LastActivity is when anything on the ticket last changed, in ms.
func (t *Ticket) LastActivity() int64 {
	var last int64
	for _, p := range t.PRs {
		last = max(last, p.UpdatedAt)
	}
	for _, a := range t.Agents {
		last = max(last, a.At)
	}
	for _, w := range t.Worktrees {
		last = max(last, w.Touched)
	}
	return last
}

// HasPR reports whether one of the ticket's PRs is for the worktree's branch.
func (t *Ticket) HasPR(w *sources.Worktree) bool {
	return slices.ContainsFunc(t.PRs, func(p *hosts.PR) bool { return p.Repo == w.Repo && p.Head == w.Branch })
}

// Count is how often a key was seen.
type Count struct {
	Key string `json:"key"`
	N   int    `json:"n"`
}

// Counts counts keys and keeps the order they were first seen in.
type Counts []Count

// Add counts key once more.
func (c *Counts) Add(key string) {
	for i := range *c {
		if (*c)[i].Key == key {
			(*c)[i].N++
			return
		}
	}
	*c = append(*c, Count{key, 1})
}

// Sorted returns the keys, most seen first; ties keep their order.
func (c Counts) Sorted() []string {
	s := slices.Clone(c)
	slices.SortStableFunc(s, func(a, b Count) int { return cmp.Compare(b.N, a.N) })
	out := make([]string, len(s))
	for i, x := range s {
		out[i] = x.Key
	}
	return out
}

// Raw is everything the sources returned: the slow, networked part. It is
// plain data, so boards can share it and rebuild from it.
type Raw struct {
	Worktrees      []*sources.Worktree       `json:"worktrees"`
	PRs            []*hosts.PR               `json:"prs"`
	ReviewRequests []hosts.ReviewRequest     `json:"reviewRequests"`
	Agents         []*sources.Agent          `json:"agents"`
	Issues         map[string]trackers.Issue `json:"issues"` // nil when the tracker is off or failed
	Errors         []string                  `json:"errors"`
	Epics          []trackers.Epic           `json:"epics"`
}

// Data is the board's state after a refresh. Boards share it through a file,
// so every field is plain data.
type Data struct {
	At             int64                 `json:"at"`           // when the data was collected, in ms
	Settings       string                `json:"settings"`     // which settings the board that built it started with
	TrackerName    string                `json:"trackerName"`  // "" when no tracker is configured
	TrackerSetup   string                `json:"trackerSetup"` // what the tracker still needs, or ""
	Prefixes       Counts                `json:"prefixes"`     // tickets per key prefix, first seen first, for the Setup view
	Tickets        []*Ticket             `json:"tickets"`
	Loose          []*sources.Agent      `json:"loose"`
	ReviewRequests []hosts.ReviewRequest `json:"reviewRequests"`
	Errors         []string              `json:"errors"`
	Hidden         int                   `json:"hidden"`
	Epics          []trackers.Epic       `json:"epics"`
	Raw            *Raw                  `json:"raw"`
}

// Model collects the data from the configured sources and joins it into tickets.
type Model struct {
	cfg     *config.Config
	reg     *trackers.Registry
	host    hosts.Host // nil when pull requests are off
	hostErr error
}

// New makes a model for the config.
func New(cfg *config.Config) *Model {
	m := &Model{cfg: cfg, reg: trackers.New(cfg.Tracker, cfg.Getenv)}
	m.host, m.hostErr = hosts.Load(cfg, cfg.Getenv)
	return m
}

func (m *Model) hostType() string {
	if m.host == nil {
		return ""
	}
	return m.cfg.Git
}

func (m *Model) tracker() trackers.Tracker { return m.reg.Tracker }

func (m *Model) trackerName() string {
	if m.tracker() == nil {
		return "undefined" // only reached when a tracker status is set, which needs a tracker
	}
	return m.tracker().Name()
}

func blockedDep(p *hosts.PR) *hosts.Dep {
	for i := range p.Deps {
		d := &p.Deps[i]
		if d.Merged != nil && !*d.Merged || d.Branch != "" && (d.Merged == nil || !*d.Merged) {
			return d
		}
	}
	return nil
}

// assess returns a ticket's tone, its next step and a short form of it.
func (m *Model) assess(t *Ticket) (tone Tone, next, short string) {
	open := util.Filter(t.PRs, (*hosts.PR).IsOpen)
	agentNeeds, needs := util.First(t.Agents, (*sources.Agent).NeedsYou)
	agentBusy, busy := util.First(t.Agents, (*sources.Agent).Busy)
	failing, _ := util.First(open, func(p *hosts.PR) bool { ci := util.Str(p.CI); return ci == "FAILURE" || ci == "ERROR" })
	conflict, _ := util.First(open, func(p *hosts.PR) bool { return p.Mergeable == "CONFLICTING" })
	changes, _ := util.First(open, func(p *hosts.PR) bool { return util.Str(p.Review) == "CHANGES_REQUESTED" || p.OpenThreads > 0 })
	ready := util.Filter(open, func(p *hosts.PR) bool {
		return !p.Draft && util.Str(p.CI) == "SUCCESS" && util.Str(p.Review) == "APPROVED" && p.Mergeable != "CONFLICTING"
	})
	mergeNow, _ := util.First(ready, func(p *hosts.PR) bool { return blockedDep(p) == nil })
	pending, _ := util.First(open, func(p *hosts.PR) bool { ci := util.Str(p.CI); return ci == "PENDING" || ci == "EXPECTED" })
	inReview, _ := util.First(open, func(p *hosts.PR) bool { return !p.Draft && util.Str(p.Review) == "REVIEW_REQUIRED" })
	draft, _ := util.First(open, func(p *hosts.PR) bool { return p.Draft })
	unpushed, _ := util.First(t.Worktrees, func(w *sources.Worktree) bool { return w.Unpushed != nil && *w.Unpushed > 0 || w.Dirty > 0 })
	// A worktree on a host other than the configured one has no PR status to go by.
	untracked := func(w *sources.Worktree) bool { return w.Host != "other" && w.Host != m.hostType() }
	noPR, _ := util.First(t.Worktrees, func(w *sources.Worktree) bool {
		return m.host != nil && w.Host == m.hostType() && !t.HasPR(w)
	})
	elsewhere, _ := util.First(t.Worktrees, untracked)
	var issueBlocked *trackers.Blocker
	if t.Issue != nil && len(t.Issue.BlockedBy) > 0 {
		issueBlocked = &t.Issue.BlockedBy[0]
	}
	tracked := m.trackerName()

	switch {
	case needs:
		return ToneYou, `Answer the agent "` + agentNeeds.Name + `"`, "◆ agent needs you"
	case failing != nil:
		return ToneBroken, "Fix failing checks on " + failing.Ref(), "✗ checks · " + failing.Ref()
	case conflict != nil:
		return ToneBroken, "Resolve merge conflicts on " + conflict.Ref(), "✗ conflicts · " + conflict.Ref()
	case changes != nil && changes.OpenThreads > 0:
		return ToneYou, fmt.Sprintf("Reply to %s on %s", util.Plural(changes.OpenThreads, "open review comment"), changes.Ref()),
			fmt.Sprintf("✎ %s · #%d", util.Plural(changes.OpenThreads, "comment"), changes.Number)
	case changes != nil:
		return ToneYou, "Address requested changes on " + changes.Ref(), "✗ changes · " + changes.Ref()
	case mergeNow != nil:
		var others []string
		for _, p := range ready {
			if p != mergeNow && blockedDep(p) == nil {
				others = append(others, p.Ref())
			}
		}
		then := ""
		if len(others) > 0 {
			then = " (then " + strings.Join(others, ", ") + ")"
		}
		return ToneReady, "Merge " + mergeNow.Ref() + then, "✓ merge " + mergeNow.Ref()
	case busy:
		return ToneBusy, `Agent working: "` + agentBusy.Name + `"`, "◐ agent working"
	case len(ready) > 0:
		dep := blockedDep(ready[0]).Name()
		return ToneWaiting, ready[0].Ref() + " is approved; merge " + dep + " first", "⇢ after " + dep
	case len(t.PRs) > 0 && len(open) == 0:
		status := ""
		if t.Issue != nil {
			status = util.Str(t.Issue.Status)
		}
		if t.Issue != nil && t.Issue.Phase == "done" {
			if len(t.Worktrees) > 0 {
				return ToneDone, "Done; worktree can be removed", "✓ done"
			}
			return ToneDone, "Merged and closed", "✓ done"
		}
		if status == "" {
			return ToneDone, "All PRs merged", "✓ merged"
		}
		after, afterShort := "", ""
		if issueBlocked != nil {
			after = fmt.Sprintf(" (blocked by %s, %s)", issueBlocked.Key, util.Str(issueBlocked.Status))
			afterShort = " · after " + issueBlocked.Key
		}
		switch t.Issue.Phase {
		case "test":
			return ToneWaiting, "Merged; waiting to be tested" + after, "◌ in test" + afterShort
		case "review":
			return ToneWaiting, "Merged; waiting for review in " + tracked, "◌ " + tracked + " review"
		case "waiting":
			return ToneWaiting, "Merged; " + strings.ToLower(status), "◌ " + strings.ToLower(status)
		}
		return ToneIdle, fmt.Sprintf("PRs merged, but %s still says %s", tracked, status), fmt.Sprintf("✓ merged · %s: %s", tracked, status)
	case issueBlocked != nil:
		return ToneWaiting, fmt.Sprintf("Blocked in %s by %s (%s)", tracked, issueBlocked.Key, util.Str(issueBlocked.Status)), "⇢ blocked by " + issueBlocked.Key
	case pending != nil:
		return ToneWaiting, "Checks running on " + pending.Ref(), "◌ checks · " + pending.Ref()
	case inReview != nil:
		return ToneWaiting, "Waiting for review on " + inReview.Ref(), "◌ in review · " + inReview.Ref()
	case draft != nil:
		return ToneIdle, "Mark " + draft.Ref() + " ready for review", "○ draft · " + draft.Ref()
	case len(open) > 0:
		return ToneWaiting, open[0].Ref() + " is open", "○ open · " + open[0].Ref()
	case unpushed != nil && !untracked(unpushed):
		what, short := "uncommitted changes", "✎ uncommitted · "+unpushed.Repo
		if unpushed.Dirty == 0 {
			what, short = fmt.Sprintf("%d unpushed", *unpushed.Unpushed), "↑ push · "+unpushed.Repo
		}
		return ToneIdle, fmt.Sprintf("Push %s/%s (%s)", unpushed.Repo, unpushed.Branch, what), short
	case noPR != nil:
		return ToneIdle, fmt.Sprintf("Open a PR for %s/%s", noPR.Repo, noPR.Branch), "○ no PR · " + noPR.Repo
	case elsewhere != nil:
		return ToneIdle, hosts.NameOf(elsewhere.Host) + " branch; PR status not tracked", "○ " + elsewhere.Host
	}
	return ToneIdle, "Nothing pending", "—"
}

func bucketOf(phase string) string {
	if phase == "waiting" {
		return "progress"
	}
	return phase
}

func (m *Model) withPhases(e trackers.Epic) trackers.Epic {
	e.URL = m.tracker().URL(e.Key)
	for i := range e.Children {
		c := &e.Children[i]
		c.Phase = m.reg.PhaseOf(util.Str(c.Status), c.Category)
		c.Bucket = bucketOf(c.Phase)
		c.URL = m.tracker().URL(c.Key)
	}
	return e
}

// gather fetches every source. prev is what the last refresh fetched, or nil;
// see carry.
func (m *Model) gather(ctx context.Context, prev *Raw) *Raw {
	raw := &Raw{Errors: []string{}, Epics: []trackers.Epic{}}
	var mu sync.Mutex
	fail := func(label string, err error) {
		mu.Lock()
		raw.Errors = append(raw.Errors, label+": "+util.ErrLine(err))
		mu.Unlock()
	}

	var wg sync.WaitGroup
	wg.Go(func() { raw.Worktrees = sources.LoadWorktrees(ctx, m.cfg) })
	raw.PRs, raw.ReviewRequests = []*hosts.PR{}, []hosts.ReviewRequest{}
	if m.host != nil {
		wg.Go(func() {
			prs, reviews, err := m.host.PullRequests(ctx)
			if err != nil {
				fail(strings.ToLower(m.host.Name()), err)
				if prev != nil {
					raw.PRs, raw.ReviewRequests = clonePRs(prev.PRs), prev.ReviewRequests
				}
				return
			}
			raw.PRs, raw.ReviewRequests = prs, reviews
			if prev != nil {
				carryMergeable(raw.PRs, prev.PRs)
			}
		})
	}
	wg.Go(func() {
		var err error
		if raw.Agents, err = m.LoadAgents(ctx, nil, nil); err != nil {
			fail("rex agents", err)
			raw.Agents = []*sources.Agent{}
		}
	})
	wg.Wait()

	if m.host != nil {
		var unknown []*hosts.Dep
		for _, p := range raw.PRs {
			p.Deps = m.host.Dependencies(p, raw.PRs)
			if p.Ticket == "" {
				continue
			}
			for i := range p.Deps {
				if d := &p.Deps[i]; d.Number != 0 && d.Merged == nil {
					unknown = append(unknown, d)
				}
			}
		}
		m.host.ResolveDeps(ctx, unknown)
	}

	var keys []string
	add := func(k string) {
		if k != "" && !slices.Contains(keys, k) && (m.cfg.Filter == "" || k == m.cfg.Filter) {
			keys = append(keys, k)
		}
	}
	for _, p := range raw.PRs {
		add(p.Ticket)
	}
	for _, a := range raw.Agents {
		add(a.Ticket)
	}
	for _, w := range raw.Worktrees {
		add(w.Ticket)
	}
	if m.hostErr != nil {
		raw.Errors = append(raw.Errors, "git: "+m.hostErr.Error())
	}
	if m.reg.Err != nil {
		raw.Errors = append(raw.Errors, "tracker: "+m.reg.Err.Error())
	}
	if t := m.tracker(); t != nil && t.Setup() == "" {
		issues, err := t.Issues(ctx, keys)
		if err != nil {
			fail(strings.ToLower(t.Name()), err)
			if prev != nil {
				raw.Issues = prev.Issues
			}
		} else {
			raw.Issues = issues
		}
	}
	return raw
}

// build joins the sources into tickets. It runs no commands.
func (m *Model) build(raw *Raw) *Data {
	cfg := m.cfg
	now := time.Now().UnixMilli()
	byKey := map[string]*Ticket{}
	var tickets []*Ticket
	get := func(key string) *Ticket {
		if t, ok := byKey[key]; ok {
			return t
		}
		t := &Ticket{Key: key, PRs: []*hosts.PR{}, Worktrees: []*sources.Worktree{}, Agents: []*sources.Agent{}}
		byKey[key] = t
		tickets = append(tickets, t)
		return t
	}

	for _, p := range raw.PRs {
		if p.Ticket == "" {
			continue
		}
		t := get(p.Ticket)
		t.PRs = append(t.PRs, p)
		if t.Title == "" {
			t.Title = conventional.ReplaceAllString(leadingJunk.ReplaceAllString(cfg.StripTicket(p.Title), ""), "")
		}
	}
	loose := []*sources.Agent{}
	for _, a := range raw.Agents {
		fresh := a.State != "done" || a.Unread || now-a.At < config.StaleAgent
		if !fresh && !cfg.ShowAll {
			continue
		}
		if a.Ticket != "" {
			get(a.Ticket).Agents = append(get(a.Ticket).Agents, a)
		} else {
			loose = append(loose, a)
		}
	}
	for _, w := range raw.Worktrees {
		if w.Ticket != "" {
			get(w.Ticket).Worktrees = append(get(w.Ticket).Worktrees, w)
		}
	}

	for _, t := range tickets {
		if t.Title == "" && len(t.Agents) > 0 {
			t.Title = strings.TrimSpace(cfg.StripTicket(t.Agents[0].Name))
		}
		if t.Title == "" && len(t.Worktrees) > 0 {
			t.Title = humanize(cfg, t.Worktrees[0].Branch)
		}
		slices.SortStableFunc(t.PRs, func(a, b *hosts.PR) int {
			return cmp.Or(cmp.Compare(util.BoolInt(a.IsMerged()), util.BoolInt(b.IsMerged())), localeCompare(a.Repo, b.Repo))
		})
		slices.SortStableFunc(t.Agents, func(a, b *sources.Agent) int { return cmp.Compare(b.At, a.At) })
	}
	// Every key prefix seen, before inactive tickets are dropped, for the Setup view.
	var prefixes Counts
	for _, t := range tickets {
		p, _, _ := strings.Cut(t.Key, "-")
		prefixes.Add(p)
	}
	if cfg.Filter != "" {
		tickets = util.Filter(tickets, func(t *Ticket) bool { return t.Key == cfg.Filter })
	}

	for _, t := range tickets {
		if tr := m.tracker(); tr != nil {
			t.URL = tr.URL(t.Key)
		}
		if i, ok := raw.Issues[t.Key]; ok {
			t.Issue = &TicketIssue{Issue: i, Phase: m.reg.PhaseOf(util.Str(i.Status), i.Category)}
		}
	}

	for _, t := range tickets {
		t.Tone, t.Next, t.Short = m.assess(t)
	}
	allMerged := func(t *Ticket) bool {
		return len(t.PRs) > 0 && !slices.ContainsFunc(t.PRs, (*hosts.PR).IsOpen)
	}
	isActive := func(t *Ticket) bool {
		if slices.ContainsFunc(t.PRs, (*hosts.PR).IsOpen) || len(t.Agents) > 0 {
			return true
		}
		if t.Issue != nil && util.Str(t.Issue.Status) != "" && t.Issue.Phase != "done" && allMerged(t) {
			return true
		}
		if slices.ContainsFunc(t.PRs, func(p *hosts.PR) bool { return now-p.MergedAt < config.RecentMerge }) {
			return t.Issue == nil || t.Issue.Phase != "done"
		}
		if len(t.PRs) > 0 {
			return false
		}
		return slices.ContainsFunc(t.Worktrees, func(w *sources.Worktree) bool { return now-w.Touched < config.StaleWorktree })
	}
	hidden := 0
	if !cfg.ShowAll && cfg.Filter == "" {
		active := util.Filter(tickets, isActive)
		hidden = len(tickets) - len(active)
		tickets = active
	}
	slices.SortStableFunc(tickets, func(a, b *Ticket) int {
		return cmp.Or(cmp.Compare(slices.Index(toneOrder, a.Tone), slices.Index(toneOrder, b.Tone)), cmp.Compare(b.LastActivity(), a.LastActivity()))
	})
	slices.SortStableFunc(loose, func(a, b *sources.Agent) int {
		return cmp.Or(cmp.Compare(util.BoolInt(b.NeedsYou()), util.BoolInt(a.NeedsYou())), cmp.Compare(b.At, a.At))
	})

	d := &Data{At: now, Prefixes: prefixes, Tickets: tickets, Loose: loose, ReviewRequests: raw.ReviewRequests, Errors: raw.Errors, Hidden: hidden, Epics: raw.Epics, Raw: raw}
	if cfg.Filter != "" {
		d.Loose, d.ReviewRequests = []*sources.Agent{}, []hosts.ReviewRequest{}
	}
	if tr := m.tracker(); tr != nil {
		d.TrackerName, d.TrackerSetup = tr.Name(), tr.Setup()
	}
	if d.Tickets == nil {
		d.Tickets = []*Ticket{}
	}
	return d
}

var (
	leadingJunk  = regexp.MustCompile(`^[\s:]+`)
	conventional = regexp.MustCompile(`^\w+(\([^)]*\))?!?:\s*`)
	branchPrefix = regexp.MustCompile(`^\w+/`)
	dashes       = regexp.MustCompile(`[-_]+`)
)

// humanize turns "feat/SHOP-12-add-cart" into "Add cart".
func humanize(c *config.Config, branch string) string {
	s := branchPrefix.ReplaceAllString(branch, "")
	s = c.StripTicket(s)
	s = strings.TrimSpace(dashes.ReplaceAllString(s, " "))
	return util.UpperFirst(s)
}

// localeCompare orders names case-insensitively first, close to a locale
// collation. (ICU would also put "_" before "-".)
func localeCompare(a, b string) int {
	return cmp.Or(strings.Compare(strings.ToLower(a), strings.ToLower(b)), strings.Compare(a, b))
}

// Collect gathers, builds and adds the epics. prev is the last data, or nil.
// A source that fails keeps what it returned for prev, so a failed request
// doesn't make tickets lose their PRs or issues until the next refresh.
func (m *Model) Collect(ctx context.Context, prev *Data) *Data {
	var last *Raw
	if prev != nil {
		last = prev.Raw
	}
	raw := m.gather(ctx, last)
	data := m.build(raw)
	if raw.Issues != nil {
		var keys []string
		for _, t := range data.Tickets {
			k := ""
			if t.Issue != nil && t.Issue.IsEpic {
				k = t.Key
			} else if t.Issue != nil {
				k = t.Issue.Parent
			}
			if k != "" && !slices.Contains(keys, k) {
				keys = append(keys, k)
			}
		}
		epics, err := m.tracker().Epics(ctx, keys)
		switch {
		case err != nil:
			raw.Errors = append(raw.Errors, strings.ToLower(m.tracker().Name())+" epics: "+util.ErrLine(err))
			epics = []trackers.Epic{}
			if last != nil && last.Epics != nil {
				epics = last.Epics // they already have their phases
			}
		default:
			for i := range epics {
				epics[i] = m.withPhases(epics[i])
			}
		}
		raw.Epics = epics
		data.Epics = epics
		data.Errors = raw.Errors
	}
	return data
}

// clonePRs copies the PRs, which gather changes, so that the board can keep
// reading the ones it shows.
func clonePRs(prs []*hosts.PR) []*hosts.PR {
	out := make([]*hosts.PR, len(prs))
	for i, p := range prs {
		q := *p
		q.Deps = slices.Clone(p.Deps)
		out[i] = &q
	}
	return out
}

// carryMergeable gives each PR whose mergeability is UNKNOWN the value it had
// in prev. GitHub works mergeability out again after every push to the base
// branch and reports UNKNOWN meanwhile, which would make a conflict vanish for
// a refresh and come back.
func carryMergeable(prs, prev []*hosts.PR) {
	for _, p := range prs {
		if p.Mergeable != "UNKNOWN" {
			continue
		}
		i := slices.IndexFunc(prev, func(q *hosts.PR) bool { return q.URL == p.URL && q.Mergeable != "UNKNOWN" && q.Mergeable != "" })
		if i >= 0 {
			p.Mergeable, p.MergeState = prev[i].Mergeable, prev[i].MergeState
		}
	}
}

// LoadAgents reads Rex's agents. reuse maps block IDs to screens read before;
// those are kept unless changed lists the block.
func (m *Model) LoadAgents(ctx context.Context, reuse map[string]*sources.Screen, changed map[string]bool) ([]*sources.Agent, error) {
	o := sources.AgentOptions{Reuse: reuse, Changed: changed}
	if m.host != nil {
		o.Mentions = m.host.Mentions
	}
	return sources.LoadAgents(ctx, m.cfg, o)
}

// Rebuild joins the same tickets with a new list of agents, without fetching
// anything else.
func (m *Model) Rebuild(d *Data, agents []*sources.Agent) *Data {
	raw := *d.Raw
	raw.Agents = agents
	return m.build(&raw)
}

// Cache writes the --json output to latest.json in the cache folder, where
// the Rex plugin reads it.
func (m *Model) Cache(d *Data) {
	out, err := m.JSON(d)
	if err != nil {
		return
	}
	// init.lua reads this file, so it's swapped in whole, never half written.
	util.WriteAtomic(filepath.Join(m.cfg.CacheDir, "latest.json"), out, 0o644)
}
