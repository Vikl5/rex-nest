package ui

import (
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Vikl5/rex-nest/internal/config"
	"github.com/Vikl5/rex-nest/internal/hosts"
	"github.com/Vikl5/rex-nest/internal/model"
	"github.com/Vikl5/rex-nest/internal/sources"
)

type agentGroup struct {
	title, glyph string
	prs          bool   // the group lists open PRs, not agents
	tone         string // overrides the items' tone for colours
	test         func(*item) bool
}

var agentGroups = []*agentGroup{
	{title: "NEEDS YOU", glyph: "◆", test: func(it *item) bool { return it.tone == "you" }},
	{title: "ERROR", glyph: "✗", test: func(it *item) bool { return it.tone == "broken" }},
	{title: "WORKING", glyph: "◐", test: func(it *item) bool { return it.tone == "busy" }},
	{title: "YOUR OPEN PRS", glyph: "⎇", prs: true, test: func(*item) bool { return false }},
	{title: "FINISHED", glyph: "●", tone: "done", test: func(it *item) bool { return it.tone == "idle" && it.a.Unread }},
	{title: "IDLE", glyph: "○", test: func(*item) bool { return true }},
}

type groupItems struct {
	g      *agentGroup
	items  []*item
	hidden int
}

func agentTone(a *sources.Agent) string {
	switch {
	case a.State == "needs":
		return "you"
	case busyRE.MatchString(a.State):
		return "busy"
	case errRE.MatchString(a.State):
		return "broken"
	}
	return "idle"
}

// allAgents lists every agent once, each with its ticket filled in.
func (b *board) allAgents() []*sources.Agent {
	if b.data == nil {
		return nil
	}
	seen := map[string]bool{}
	var out []*sources.Agent
	add := func(a sources.Agent) {
		if !seen[a.BlockID] {
			seen[a.BlockID] = true
			out = append(out, &a)
		}
	}
	for _, t := range b.data.Tickets {
		for _, a := range t.Agents {
			c := *a
			if c.Ticket == "" {
				c.Ticket = t.Key
			}
			add(c)
		}
	}
	for _, a := range b.data.Loose {
		add(*a)
	}
	return out
}

// matches says whether every word of the search is in the text.
func (b *board) matches(parts ...string) bool {
	words := strings.Fields(strings.ToLower(b.query))
	if len(words) == 0 {
		return true
	}
	var hay []string
	for _, p := range parts {
		if p != "" {
			hay = append(hay, p)
		}
	}
	text := strings.ToLower(strings.Join(hay, " "))
	for _, w := range words {
		if !strings.Contains(text, w) {
			return false
		}
	}
	return true
}

func (b *board) matchesAgent(a *sources.Agent) bool {
	parts := []string{a.Name, a.Ticket, a.Place, a.Cwd, a.Message}
	if a.Screen != nil {
		parts = append(parts, a.Screen.Prompt, a.Screen.Recap, a.Screen.Hay)
	}
	return b.matches(parts...)
}

func mentionsPR(a *sources.Agent, p *hosts.PR) bool {
	s := a.Screen
	return s != nil && (slices.Contains(s.Mentions, fmt.Sprintf("%s#%d", p.Repo, p.Number)) ||
		slices.Contains(s.Numbers, p.Number) && strings.Contains(s.Hay, strings.ToLower(p.Repo)))
}

func recent(list []*sources.Agent) []*sources.Agent {
	out := slices.Clone(list)
	slices.SortStableFunc(out, func(x, y *sources.Agent) int { return int(y.At - x.At) })
	return out
}

func filterAgents(list []*sources.Agent, ok func(*sources.Agent) bool) []*sources.Agent {
	var out []*sources.Agent
	for _, a := range list {
		if ok(a) {
			out = append(out, a)
		}
	}
	return out
}

// prEntries lists your open PRs, each with the agent most likely working on it.
func (b *board) prEntries() []*item {
	agents := b.allAgents()
	var out []*item
	if b.data == nil {
		return out
	}
	for _, t := range b.data.Tickets {
		for _, p := range t.PRs {
			if p.State != "OPEN" {
				continue
			}
			linked := recent(filterAgents(agents, func(a *sources.Agent) bool { return mentionsPR(a, p) }))
			own := recent(filterAgents(agents, func(a *sources.Agent) bool { return a.Ticket == t.Key }))
			focus := func(a *sources.Agent) int {
				set := map[int]bool{}
				for _, m := range a.Screen.Mentions {
					_, num, _ := strings.Cut(m, "#")
					n, _ := strconv.Atoi(num)
					set[n] = true
				}
				for _, n := range a.Screen.Numbers {
					set[n] = true
				}
				return len(set)
			}
			var agent *sources.Agent
			text := strings.ToUpper(p.Title + " " + p.Head + " " + p.Body)
			candidates := []func() *sources.Agent{
				func() *sources.Agent {
					return first(recent(filterAgents(agents, func(a *sources.Agent) bool { return a.Branch != "" && a.Branch == p.Head })))
				},
				func() *sources.Agent {
					return first(filterAgents(own, func(a *sources.Agent) bool { return slices.Contains(linked, a) }))
				},
				func() *sources.Agent { return first(own) },
				func() *sources.Agent {
					return first(recent(filterAgents(agents, func(a *sources.Agent) bool { return a.Ticket != "" && strings.Contains(text, a.Ticket) })))
				},
				func() *sources.Agent {
					byFocus := slices.Clone(linked)
					slices.SortStableFunc(byFocus, func(x, y *sources.Agent) int { return focus(x) - focus(y) })
					return first(byFocus)
				},
			}
			for _, c := range candidates {
				if agent = c(); agent != nil {
					break
				}
			}
			var all []*sources.Agent
			if agent != nil {
				all = []*sources.Agent{agent}
				for _, a := range linked {
					if !slices.Contains(all, a) {
						all = append(all, a)
					}
				}
			}
			out = append(out, &item{kind: "pr", key: "pr:" + p.URL, tone: t.Tone, p: p, t: t, a: agent, linked: all})
		}
	}
	return out
}

func first(list []*sources.Agent) *sources.Agent {
	if len(list) == 0 {
		return nil
	}
	return list[0]
}

// agentItems groups the agents and open PRs for the Agents view.
func (b *board) agentItems() []groupItems {
	prs := b.prEntries()
	covered := map[string]bool{}
	for _, e := range prs {
		for _, a := range e.linked {
			covered[a.BlockID] = true
		}
	}
	now := time.Now().UnixMilli()
	var its []*item
	for _, a := range b.allAgents() {
		it := &item{kind: "agent", key: "agent:" + a.BlockID, tone: agentTone(a), a: a}
		keep := b.cfg.ShowAll || it.tone != "idle" || now-a.At < 7*config.Day
		if b.query != "" {
			keep = b.matchesAgent(a)
		}
		urgent := it.tone == "you" || it.tone == "busy" || it.tone == "broken"
		if keep && (urgent || !covered[a.BlockID]) {
			its = append(its, it)
		}
	}
	prShown := prs
	if b.query != "" {
		prShown = nil
		for _, e := range prs {
			name := fmt.Sprintf("%s %s %s #%d %s", e.t.Key, model.TitleOf(e.t), e.p.Repo, e.p.Number, e.p.Title)
			if b.matches(name) || e.a != nil && b.matchesAgent(e.a) {
				prShown = append(prShown, e)
			}
		}
	}
	var out []groupItems
	for _, g := range agentGroups {
		if g.prs {
			out = append(out, groupItems{g: g, items: prShown})
			continue
		}
		var mine []*item
		for _, it := range its {
			if it.group == nil && g.test(it) {
				mine = append(mine, it)
			}
		}
		slices.SortStableFunc(mine, func(x, y *item) int { return int(y.a.At - x.a.At) })
		for _, it := range mine {
			it.group = g
		}
		if g.title == "IDLE" && !b.showIdle && b.query == "" {
			out = append(out, groupItems{g: g, hidden: len(mine)})
			continue
		}
		out = append(out, groupItems{g: g, items: mine})
	}
	return out
}

func (b *board) agentList() []*item {
	var out []*item
	for _, g := range b.agentItems() {
		out = append(out, g.items...)
	}
	return out
}

func prChips(p *hosts.PR) []Seg {
	state := Seg{"ready for review", sText}
	switch {
	case p.Draft:
		state = Seg{"draft", sMuted}
	case p.Mergeable == "CONFLICTING":
		state = Seg{"conflicts", sRed}
	}
	ci := Seg{"· no checks", sMuted}
	switch c := derefOr(p.CI, ""); {
	case c == "SUCCESS":
		ci = Seg{"✓ checks", sGreen}
	case c == "FAILURE" || c == "ERROR":
		ci = Seg{"✗ checks", sRed}
	case c != "":
		ci = Seg{"◌ checks", sYellow}
	}
	review := Seg{"◌ not reviewed", sMuted}
	switch r := derefOr(p.Review, ""); {
	case p.OpenThreads > 0:
		review = Seg{fmt.Sprintf("✎ %d comment%s", p.OpenThreads, plural(p.OpenThreads)), sYellow}
	case r == "APPROVED":
		review = Seg{"✓ approved", sGreen}
	case r == "CHANGES_REQUESTED":
		review = Seg{"✗ changes requested", sRed}
	}
	return []Seg{state, {"  ", ""}, ci, {"  ", ""}, review}
}

func nextOf(a *sources.Agent) string {
	if a == nil {
		return ""
	}
	s := a.Message
	if a.Screen != nil {
		s = cmp3(a.Screen.Next, a.Message, a.Screen.Recap)
	}
	return spacesRE.ReplaceAllString(headingRE.ReplaceAllString(s, ""), " ")
}

func cmp3(xs ...string) string {
	for _, x := range xs {
		if x != "" {
			return x
		}
	}
	return ""
}

func tilde(path string) string {
	if home, err := os.UserHomeDir(); err == nil {
		return strings.Replace(path, home, "~", 1)
	}
	return path
}

type agentRowText struct {
	key  string
	text string
}

// agentsView draws the grouped agents and PRs in W x height cells.
func (b *board) agentsView(W, top, height int) []string {
	var rows []agentRowText
	blank := strings.Repeat(" ", W)
	selRow := 0
	row := func(it *item, isSel bool, bar string, l1, r1, l2 []Seg) {
		if isSel {
			selRow = len(rows)
		}
		rows = append(rows,
			agentRowText{it.key, bar + spread(l1, r1, W-4) + " "},
			agentRowText{it.key, bar + fit(append([]Seg{{"   ", ""}}, l2...), W-4) + " "})
	}
	prs := b.prEntries()
	for _, gi := range b.agentItems() {
		g, list := gi.g, gi.items
		if gi.hidden > 0 {
			if len(rows) > 0 {
				rows = append(rows, agentRowText{"", blank})
			}
			rows = append(rows, agentRowText{"", fit([]Seg{{"  " + g.title + " ", sMuted}, {strconv.Itoa(gi.hidden), sMuted}, {"   z", sBold}, {" to show", sMuted}}, W)})
			continue
		}
		if len(list) == 0 {
			continue
		}
		tone := g.tone
		if g.prs {
			tone = "ready"
		} else if tone == "" {
			tone = list[0].tone
		}
		if len(rows) > 0 {
			rows = append(rows, agentRowText{"", blank})
		}
		rows = append(rows, agentRowText{"", fit([]Seg{{"  " + g.title + " ", toneStyle[tone][1]}, {strconv.Itoa(len(list)), sMuted}}, W)})
		for _, it := range list {
			isSel := it.key == b.agentKey
			if it.kind == "pr" {
				p, t, a := it.p, it.t, it.a
				toneBold := toneStyle[it.tone][1]
				bar := pick(isSel, toneBold.On(" ┃ "), "   ")
				status := ""
				if t.Issue != nil && derefOr(t.Issue.Status, "") != "" {
					status = fmt.Sprintf("   %s: %s", b.data.TrackerName, *t.Issue.Status)
				}
				row(it, isSel, bar,
					[]Seg{{"⎇  ", toneBold}, {t.Key, toneBold}, {"  ", ""}, {cmp3(model.TitleOf(t), p.Title), pick(isSel, sBold, sText)}},
					[]Seg{{fmt.Sprintf("%s #%d", p.Repo, p.Number), sText}, {status, sMuted}},
					append(prChips(p), Seg{"   → ", sMuted}, Seg{cmp3(nextOf(a), t.Next), pick(isSel, sText, sMuted)}))
				continue
			}
			a := it.a
			toneBold := toneStyle[cmp3(g.tone, it.tone)][1]
			bar := pick(isSel, toneBold.On(" ┃ "), "   ")
			l1 := []Seg{{g.glyph + "  ", toneBold}}
			if a.Ticket != "" && !strings.Contains(a.Name, a.Ticket) {
				l1 = append(l1, Seg{a.Ticket, toneBold}, Seg{"  ", ""})
			}
			l1 = append(l1, Seg{a.Name, pick(isSel, sBold, sText)})
			var l2 []Seg
			for _, e := range prs {
				if mentionsPR(a, e.p) {
					l2 = append(l2, Seg{fmt.Sprintf("⎇ %s #%d", e.p.Repo, e.p.Number), sText}, Seg{"   ", ""})
				}
			}
			switch next := nextOf(a); {
			case next != "":
				l2 = append(l2, Seg{"→ " + next, sMuted})
			case a.Cwd != "":
				l2 = append(l2, Seg{"⌂ " + tilde(a.Cwd), sMuted})
			}
			row(it, isSel, bar, l1, []Seg{{a.Place, sMuted}, {"   " + shortAgo(a.At) + " ago", sMuted}}, l2)
		}
	}
	if len(rows) == 0 {
		msg := "  No agents running in Rex. Agents show up here when Claude Code runs in a Rex pane."
		if b.query != "" {
			msg = "  Nothing matches “" + b.query + "”."
		}
		return []string{blank, fit([]Seg{{msg, sMuted}}, W)}
	}
	scroll := min(b.agentScroll, max(0, len(rows)-height))
	if selRow < scroll {
		scroll = max(0, selRow-1)
	}
	if selRow+2 > scroll+height {
		scroll = selRow + 2 - height
	}
	b.agentScroll = scroll
	var out []string
	for i, r := range rows[scroll:min(len(rows), scroll+height)] {
		if r.key != "" {
			b.hits = append(b.hits, hit{r.key, 0, W - 1, top + i, top + i})
		}
		out = append(out, r.text)
	}
	return out
}
