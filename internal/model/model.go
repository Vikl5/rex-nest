// Package model joins the sources into tickets and decides each ticket's tone
// and next step.
package model

import (
	"cmp"
	"fmt"
	"os"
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

var toneOrder = []string{"you", "broken", "ready", "busy", "waiting", "idle", "done"}

var toneLabel = map[string]string{
	"you": "NEEDS YOU", "broken": "BROKEN", "ready": "READY", "busy": "IN PROGRESS",
	"waiting": "WAITING", "idle": "IDLE", "done": "DONE",
}

// TicketIssue is the tracker's view of a ticket plus its phase.
type TicketIssue struct {
	trackers.Issue
	Phase string `json:"phase"`
}

type Ticket struct {
	Key       string              `json:"key"`
	Title     string              `json:"title"`
	PRs       []*hosts.PR         `json:"prs"`
	Worktrees []*sources.Worktree `json:"worktrees"`
	Agents    []*sources.Agent    `json:"agents"`
	URL       *string             `json:"url"`
	Issue     *TicketIssue        `json:"issue"`
	Tone      string              `json:"tone"`
	Next      string              `json:"next"`
	Short     string              `json:"short"`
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

type Model struct {
	cfg     *config.Config
	reg     *trackers.Registry
	host    hosts.Host // nil when pull requests are off
	hostErr string
}

func New(cfg *config.Config) *Model {
	m := &Model{cfg: cfg, reg: trackers.New(cfg.Tracker, os.Getenv)}
	m.host, m.hostErr = hosts.Load(cfg, os.Getenv)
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

func ref(p *hosts.PR) string { return fmt.Sprintf("%s #%d", p.Repo, p.Number) }

func plural(n int, w string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, w)
	}
	return fmt.Sprintf("%d %ss", n, w)
}

func first[T any](xs []T, ok func(T) bool) (T, bool) {
	for _, x := range xs {
		if ok(x) {
			return x, true
		}
	}
	var zero T
	return zero, false
}

func filter[T any](xs []T, ok func(T) bool) []T {
	out := []T{}
	for _, x := range xs {
		if ok(x) {
			out = append(out, x)
		}
	}
	return out
}

var busyRE = regexp.MustCompile(`work|busy|run|think`)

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
func (m *Model) assess(t *Ticket) (tone, next, short string) {
	open := filter(t.PRs, func(p *hosts.PR) bool { return p.State == "OPEN" })
	agentNeeds, needs := first(t.Agents, func(a *sources.Agent) bool { return a.State == "needs" })
	agentBusy, busy := first(t.Agents, func(a *sources.Agent) bool { return busyRE.MatchString(a.State) })
	failing, _ := first(open, func(p *hosts.PR) bool { ci := util.Str(p.CI); return ci == "FAILURE" || ci == "ERROR" })
	conflict, _ := first(open, func(p *hosts.PR) bool { return p.Mergeable == "CONFLICTING" })
	changes, _ := first(open, func(p *hosts.PR) bool { return util.Str(p.Review) == "CHANGES_REQUESTED" || p.OpenThreads > 0 })
	ready := filter(open, func(p *hosts.PR) bool {
		return !p.Draft && util.Str(p.CI) == "SUCCESS" && util.Str(p.Review) == "APPROVED" && p.Mergeable != "CONFLICTING"
	})
	mergeNow, _ := first(ready, func(p *hosts.PR) bool { return blockedDep(p) == nil })
	pending, _ := first(open, func(p *hosts.PR) bool { ci := util.Str(p.CI); return ci == "PENDING" || ci == "EXPECTED" })
	inReview, _ := first(open, func(p *hosts.PR) bool { return !p.Draft && util.Str(p.Review) == "REVIEW_REQUIRED" })
	draft, _ := first(open, func(p *hosts.PR) bool { return p.Draft })
	unpushed, _ := first(t.Worktrees, func(w *sources.Worktree) bool { return w.Unpushed != nil && *w.Unpushed > 0 || w.Dirty > 0 })
	// A worktree on a host other than the configured one has no PR status to go by.
	untracked := func(w *sources.Worktree) bool { return w.Host != "other" && w.Host != m.hostType() }
	noPR, _ := first(t.Worktrees, func(w *sources.Worktree) bool {
		return m.host != nil && w.Host == m.hostType() &&
			!slices.ContainsFunc(t.PRs, func(p *hosts.PR) bool { return p.Repo == w.Repo && p.Head == w.Branch })
	})
	elsewhere, _ := first(t.Worktrees, untracked)
	var issueBlocked *trackers.Blocker
	if t.Issue != nil && len(t.Issue.BlockedBy) > 0 {
		issueBlocked = &t.Issue.BlockedBy[0]
	}
	tracked := m.trackerName()

	switch {
	case needs:
		return "you", `Answer the agent "` + agentNeeds.Name + `"`, "◆ agent needs you"
	case failing != nil:
		return "broken", "Fix failing checks on " + ref(failing), "✗ checks · " + ref(failing)
	case conflict != nil:
		return "broken", "Resolve merge conflicts on " + ref(conflict), "✗ conflicts · " + ref(conflict)
	case changes != nil && changes.OpenThreads > 0:
		return "you", fmt.Sprintf("Reply to %s on %s", plural(changes.OpenThreads, "open review comment"), ref(changes)),
			fmt.Sprintf("✎ %s · #%d", plural(changes.OpenThreads, "comment"), changes.Number)
	case changes != nil:
		return "you", "Address requested changes on " + ref(changes), "✗ changes · " + ref(changes)
	case mergeNow != nil:
		var others []string
		for _, p := range ready {
			if p != mergeNow && blockedDep(p) == nil {
				others = append(others, ref(p))
			}
		}
		then := ""
		if len(others) > 0 {
			then = " (then " + strings.Join(others, ", ") + ")"
		}
		return "ready", "Merge " + ref(mergeNow) + then, "✓ merge " + ref(mergeNow)
	case busy:
		return "busy", `Agent working: "` + agentBusy.Name + `"`, "◐ agent working"
	case len(ready) > 0:
		d := blockedDep(ready[0])
		dep := d.Branch
		if d.Number != 0 {
			dep = fmt.Sprintf("%s #%d", d.Repo, d.Number)
		}
		return "waiting", ref(ready[0]) + " is approved; merge " + dep + " first", "⇢ after " + dep
	case len(t.PRs) > 0 && len(open) == 0:
		status := ""
		if t.Issue != nil {
			status = util.Str(t.Issue.Status)
		}
		if t.Issue != nil && t.Issue.Phase == "done" {
			if len(t.Worktrees) > 0 {
				return "done", "Done; worktree can be removed", "✓ done"
			}
			return "done", "Merged and closed", "✓ done"
		}
		if status == "" {
			return "done", "All PRs merged", "✓ merged"
		}
		after, afterShort := "", ""
		if issueBlocked != nil {
			after = fmt.Sprintf(" (blocked by %s, %s)", issueBlocked.Key, util.Str(issueBlocked.Status))
			afterShort = " · after " + issueBlocked.Key
		}
		switch t.Issue.Phase {
		case "test":
			return "waiting", "Merged; waiting to be tested" + after, "◌ in test" + afterShort
		case "review":
			return "waiting", "Merged; waiting for review in " + tracked, "◌ " + tracked + " review"
		case "waiting":
			return "waiting", "Merged; " + strings.ToLower(status), "◌ " + strings.ToLower(status)
		}
		return "idle", fmt.Sprintf("PRs merged, but %s still says %s", tracked, status), fmt.Sprintf("✓ merged · %s: %s", tracked, status)
	case issueBlocked != nil:
		return "waiting", fmt.Sprintf("Blocked in %s by %s (%s)", tracked, issueBlocked.Key, util.Str(issueBlocked.Status)), "⇢ blocked by " + issueBlocked.Key
	case pending != nil:
		return "waiting", "Checks running on " + ref(pending), "◌ checks · " + ref(pending)
	case inReview != nil:
		return "waiting", "Waiting for review on " + ref(inReview), "◌ in review · " + ref(inReview)
	case draft != nil:
		return "idle", "Mark " + ref(draft) + " ready for review", "○ draft · " + ref(draft)
	case len(open) > 0:
		return "waiting", ref(open[0]) + " is open", "○ open · " + ref(open[0])
	case unpushed != nil && !untracked(unpushed):
		what, short := "uncommitted changes", "✎ uncommitted · "+unpushed.Repo
		if unpushed.Dirty == 0 {
			what, short = fmt.Sprintf("%d unpushed", *unpushed.Unpushed), "↑ push · "+unpushed.Repo
		}
		return "idle", fmt.Sprintf("Push %s/%s (%s)", unpushed.Repo, unpushed.Branch, what), short
	case noPR != nil:
		return "idle", fmt.Sprintf("Open a PR for %s/%s", noPR.Repo, noPR.Branch), "○ no PR · " + noPR.Repo
	case elsewhere != nil:
		return "idle", hosts.NameOf(elsewhere.Host) + " branch; PR status not tracked", "○ " + elsewhere.Host
	}
	return "idle", "Nothing pending", "—"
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

// gather fetches every source.
func (m *Model) gather() *Raw {
	raw := &Raw{Errors: []string{}, Epics: []trackers.Epic{}}
	var mu sync.Mutex
	fail := func(label string, err error) {
		mu.Lock()
		raw.Errors = append(raw.Errors, label+": "+util.ErrLine(err))
		mu.Unlock()
	}

	var wg sync.WaitGroup
	wg.Go(func() { raw.Worktrees = sources.LoadWorktrees(m.cfg) })
	raw.PRs, raw.ReviewRequests = []*hosts.PR{}, []hosts.ReviewRequest{}
	if m.host != nil {
		wg.Go(func() {
			prs, reviews, err := m.host.PullRequests()
			if err != nil {
				fail(strings.ToLower(m.host.Name()), err)
				return
			}
			raw.PRs, raw.ReviewRequests = prs, reviews
		})
	}
	wg.Go(func() {
		var err error
		if raw.Agents, err = m.LoadAgents(nil, nil); err != nil {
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
		m.host.ResolveDeps(unknown)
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
	if m.hostErr != "" {
		raw.Errors = append(raw.Errors, "git: "+m.hostErr)
	}
	if m.reg.Err != "" {
		raw.Errors = append(raw.Errors, "tracker: "+m.reg.Err)
	}
	if t := m.tracker(); t != nil && t.Setup() == "" {
		issues, err := t.Issues(keys)
		if err != nil {
			fail(strings.ToLower(t.Name()), err)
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
			t.Title = util.Humanize(cfg, t.Worktrees[0].Branch)
		}
		slices.SortStableFunc(t.PRs, func(a, b *hosts.PR) int {
			return cmp.Or(cmp.Compare(boolInt(a.State == "MERGED"), boolInt(b.State == "MERGED")), localeCompare(a.Repo, b.Repo))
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
		tickets = filter(tickets, func(t *Ticket) bool { return t.Key == cfg.Filter })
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
		return len(t.PRs) > 0 && !slices.ContainsFunc(t.PRs, func(p *hosts.PR) bool { return p.State == "OPEN" })
	}
	isActive := func(t *Ticket) bool {
		if slices.ContainsFunc(t.PRs, func(p *hosts.PR) bool { return p.State == "OPEN" }) || len(t.Agents) > 0 {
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
		active := filter(tickets, isActive)
		hidden = len(tickets) - len(active)
		tickets = active
	}
	lastActivity := func(t *Ticket) int64 {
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
	slices.SortStableFunc(tickets, func(a, b *Ticket) int {
		return cmp.Or(cmp.Compare(slices.Index(toneOrder, a.Tone), slices.Index(toneOrder, b.Tone)), cmp.Compare(lastActivity(b), lastActivity(a)))
	})
	slices.SortStableFunc(loose, func(a, b *sources.Agent) int {
		return cmp.Or(cmp.Compare(boolInt(b.State == "needs"), boolInt(a.State == "needs")), cmp.Compare(b.At, a.At))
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
)

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// localeCompare orders names case-insensitively first, close to a locale
// collation. (ICU would also put "_" before "-".)
func localeCompare(a, b string) int {
	return cmp.Or(strings.Compare(strings.ToLower(a), strings.ToLower(b)), strings.Compare(a, b))
}

// Collect gathers, builds and adds the epics.
func (m *Model) Collect() *Data {
	raw := m.gather()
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
		epics, err := m.tracker().Epics(keys)
		if err != nil {
			raw.Errors = append(raw.Errors, strings.ToLower(m.tracker().Name())+" epics: "+util.ErrLine(err))
			epics = []trackers.Epic{}
		}
		for i := range epics {
			epics[i] = m.withPhases(epics[i])
		}
		raw.Epics = epics
		data.Epics = epics
		data.Errors = raw.Errors
	}
	return data
}

// LoadAgents reads Rex's agents. reuse maps block IDs to screens read before;
// those are kept unless changed lists the block.
func (m *Model) LoadAgents(reuse map[string]*sources.Screen, changed map[string]bool) ([]*sources.Agent, error) {
	o := sources.AgentOptions{Reuse: reuse, Changed: changed}
	if m.host != nil {
		o.Mentions = m.host.Mentions
	}
	return sources.LoadAgents(m.cfg, o)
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
