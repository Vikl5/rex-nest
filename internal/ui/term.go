// Package ui draws the full-screen board and the plain-text output. term.go
// holds the styled-text helpers.
package ui

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Vikl5/rex-nest/internal/config"
	"github.com/Vikl5/rex-nest/internal/hosts"
	"github.com/Vikl5/rex-nest/internal/model"
	"github.com/Vikl5/rex-nest/internal/sources"
	"github.com/Vikl5/rex-nest/internal/util"
)

// Style is an SGR code; "" leaves text plain. Styles are strings so they can
// be compared: the graph's cell grid merges runs of cells that share one.
type Style string

func st(code string) Style { return Style(code) }

// On wraps s in the style.
func (c Style) On(s string) string {
	if c == "" {
		return s
	}
	return "\x1b[" + string(c) + "m" + s + "\x1b[0m"
}

var (
	sText, sBold, sMuted         = st("39"), st("1"), st("90")
	sRed, sGreen, sYellow, sBlue = st("31"), st("32"), st("33"), st("34")
	sMagenta, sCyan              = st("35"), st("36")
	bRed, bGreen, bYellow, bBlue = st("1;31"), st("1;32"), st("1;33"), st("1;34")
	bMagenta, bCyan, bMuted      = st("1;35"), st("1;36"), st("1;90")
)

// toneReview is the tone of a review request on the board.
const toneReview model.Tone = "review"

// toneStyle is the plain and the bold style of each tone.
var toneStyle = map[model.Tone][2]Style{
	toneReview:        {sCyan, bCyan},
	model.ToneYou:     {sYellow, bYellow},
	model.ToneBroken:  {sRed, bRed},
	model.ToneReady:   {sGreen, bGreen},
	model.ToneBusy:    {sBlue, bBlue},
	model.ToneWaiting: {sMagenta, bMagenta},
	model.ToneIdle:    {sMuted, sBold},
	model.ToneDone:    {sGreen, bGreen},
}

type toneWord struct {
	tone  model.Tone
	words string
}

// toneWords are the tones the summaries count, most urgent first, and what
// a count of each says: "2 need you".
var toneWords = []toneWord{{model.ToneYou, "need you"}, {model.ToneBroken, "broken"}, {model.ToneReady, "ready to merge"}, {model.ToneBusy, "in progress"}, {model.ToneWaiting, "waiting"}}

type column struct {
	title string
	tones []model.Tone
	style Style
}

var columns = []column{
	{"NEEDS YOU", []model.Tone{model.ToneYou, model.ToneBroken}, bYellow},
	{"TO REVIEW", []model.Tone{toneReview}, bCyan},
	{"READY TO MERGE", []model.Tone{model.ToneReady}, bGreen},
	{"IN PROGRESS", []model.Tone{model.ToneBusy}, bBlue},
	{"WAITING", []model.Tone{model.ToneWaiting}, bMagenta},
	{"UP NEXT", []model.Tone{model.ToneIdle, model.ToneDone}, bMuted},
}

type box struct{ tl, tr, bl, br, h, v string }

var (
	round = box{"╭", "╮", "╰", "╯", "─", "│"}
	heavy = box{"┏", "┓", "┗", "┛", "━", "┃"}
)

const (
	cardH   = 5
	detailH = 10
)

// Seg is a piece of text and its style.
type Seg struct {
	Text  string
	Style Style
}

func width(s string) int { return utf8.RuneCountInString(s) }

func segsWidth(segs []Seg) int {
	n := 0
	for _, s := range segs {
		n += width(s.Text)
	}
	return n
}

var lineBreaks = regexp.MustCompile(`[\r\n\t]+`)

// fit draws segs in exactly w columns, cutting with "…" when they don't fit.
func fit(segs []Seg, w int) string {
	var b strings.Builder
	used := 0
	for _, s := range segs {
		if used >= w {
			break
		}
		chars := []rune(lineBreaks.ReplaceAllString(s.Text, " "))
		if used+len(chars) > w {
			chars = append(chars[:max(0, w-used-1)], '…')
		}
		used += len(chars)
		b.WriteString(s.Style.On(string(chars)))
	}
	return b.String() + strings.Repeat(" ", max(0, w-used))
}

// spread puts left at the start and right at the end of w columns.
func spread(left, right []Seg, w int) string {
	rw := segsWidth(right)
	if rw == 0 || rw+2 > w {
		return fit(left, w)
	}
	return fit(left, w-rw-1) + " " + fit(right, rw)
}

func frameTop(w int, bx box, border Style, title, right []Seg) string {
	tw, rw := segsWidth(title), segsWidth(right)
	inner := w - 2
	if tw == 0 {
		return border.On(bx.tl + strings.Repeat(bx.h, inner) + bx.tr)
	}
	extra := 0
	if rw > 0 {
		extra = rw + 3
	}
	titleW := min(tw, inner-4-extra)
	fill := inner - 3 - titleW - extra
	s := border.On(bx.tl+bx.h+" ") + fit(title, titleW) + border.On(" "+strings.Repeat(bx.h, max(0, fill)))
	if rw > 0 {
		s += border.On(" ") + fit(right, rw) + border.On(" "+bx.h)
	}
	return s + border.On(bx.tr)
}

func frameBottom(w int, bx box, border Style, footer []Seg) string {
	bx.tl, bx.tr = bx.bl, bx.br
	return frameTop(w, bx, border, footer, nil)
}

func frameRow(w int, bx box, border Style, segs []Seg) string {
	return frameRaw(bx, border, fit(segs, w-4))
}

func frameRaw(bx box, border Style, inner string) string {
	return border.On(bx.v) + " " + inner + " " + border.On(bx.v)
}

func shortAgo(ms int64) string {
	if ms == 0 {
		return ""
	}
	d := time.Now().UnixMilli() - ms
	switch {
	case d < 3_600_000:
		return fmt.Sprintf("%dm", max(1, d/60_000))
	case d < config.Day:
		return fmt.Sprintf("%dh", d/3_600_000)
	}
	return fmt.Sprintf("%dd", d/config.Day)
}

func pad(s string, n int) string { return s + strings.Repeat(" ", max(0, n-width(s))) }

// tint is a colour role. The board turns it into a Style and the plain text
// into a 256-colour code, so both describe a PR or an agent the same way.
type tint int

const (
	tMuted tint = iota
	tText
	tRed
	tGreen
	tYellow
	tBlue
	tMagenta
)

func (t tint) style() Style {
	return [...]Style{tMuted: sMuted, tText: sText, tRed: sRed, tGreen: sGreen, tYellow: sYellow, tBlue: sBlue, tMagenta: sMagenta}[t]
}

// label is a short status text and its colour role.
type label struct {
	text string
	tint tint
}

func (l label) seg() Seg { return Seg{l.text, l.tint.style()} }

// prStateLabel is a PR's state: merged, closed, draft, conflicts, behind or open.
func prStateLabel(p *hosts.PR) label {
	switch {
	case p.IsMerged():
		return label{"merged", tMagenta}
	case p.State == "CLOSED":
		return label{"closed", tMuted}
	case p.Draft:
		return label{"draft", tMuted}
	case p.Mergeable == "CONFLICTING":
		return label{"conflicts", tRed}
	case p.MergeState == "BEHIND":
		return label{"behind", tYellow}
	}
	return label{"open", tText}
}

// ciLabel is the state of a PR's checks.
func ciLabel(ci string) label {
	switch ci {
	case "SUCCESS":
		return label{"✓ checks", tGreen}
	case "FAILURE", "ERROR":
		return label{"✗ checks", tRed}
	case "PENDING", "EXPECTED":
		return label{"◌ checks", tYellow}
	}
	return label{"· no checks", tMuted}
}

// reviewLabel is the state of a PR's review, open comments first.
func reviewLabel(p *hosts.PR) label {
	switch r := util.Str(p.Review); {
	case p.OpenThreads > 0:
		return label{"✎ " + util.Plural(p.OpenThreads, "comment"), tYellow}
	case r == "APPROVED":
		return label{"✓ approved", tGreen}
	case r == "CHANGES_REQUESTED":
		return label{"✗ changes", tRed}
	case r == "REVIEW_REQUIRED":
		return label{"◌ in review", tMuted}
	}
	return label{"· no review", tMuted}
}

// agentBadge is an agent's state as a badge.
func agentBadge(a *sources.Agent) label {
	switch {
	case a.NeedsYou():
		return label{"◆ needs you", tYellow}
	case a.Busy():
		return label{"◐ working", tBlue}
	case a.Failed():
		return label{"✗ error", tRed}
	case a.Unread:
		return label{"● finished", tGreen}
	}
	return label{"○ " + a.State, tMuted}
}

// worktreeLabels describes a worktree without a PR: its host when PRs there
// aren't supported, uncommitted changes and unpushed commits.
func worktreeLabels(w *sources.Worktree) []label {
	out := []label{{"no PR", tMuted}}
	if hosts.Unsupported(w.Host) {
		out[0] = label{w.Host, tBlue}
	}
	if w.Dirty > 0 {
		out = append(out, label{fmt.Sprintf("✎ %d uncommitted", w.Dirty), tYellow})
	}
	switch {
	case w.Unpushed == nil:
		out = append(out, label{"not pushed", tMuted})
	case *w.Unpushed > 0:
		out = append(out, label{fmt.Sprintf("↑ %d unpushed", *w.Unpushed), tYellow})
	}
	return out
}

func prRow(p *hosts.PR, repoW int) []Seg {
	state, ci, review := prStateLabel(p).seg(), Seg{}, Seg{}
	if !p.IsMerged() {
		ci, review = ciLabel(util.Str(p.CI)).seg(), reviewLabel(p).seg()
	}
	row := []Seg{
		{"⎇ ", sMuted},
		{pad(p.Repo, repoW), sText},
		{pad(fmt.Sprintf(" #%d", p.Number), 8), sMuted},
		{pad(state.Text, 11), state.Style},
		{pad(ci.Text, 12), ci.Style},
		{pad(review.Text, 14), review.Style},
	}
	if !p.IsMerged() {
		for _, d := range p.Deps {
			if d.Merged != nil && *d.Merged {
				row = append(row, Seg{"  ✓ after " + d.Name(), sMuted})
			} else {
				row = append(row, Seg{"  ⇢ after " + d.Name(), sYellow})
			}
		}
	}
	return row
}

var (
	headingRE = regexp.MustCompile(`^#+\s*`)
	spacesRE  = regexp.MustCompile(`\s+`)
)

func agentRow(a *sources.Agent) []Seg {
	badge := agentBadge(a)
	msg := spacesRE.ReplaceAllString(headingRE.ReplaceAllString(a.Message, ""), " ")
	what := a.Name
	if msg != "" {
		what = "“" + msg + "”"
	}
	return []Seg{
		{"◇ ", sMuted},
		{pad(badge.text, 14), badge.tint.style()},
		{fmt.Sprintf("%s · %s ago   ", a.Place, shortAgo(a.At)), sMuted},
		{what, sText},
	}
}

func worktreeRow(w *sources.Worktree) []Seg {
	var bits []string
	for _, l := range worktreeLabels(w) {
		bits = append(bits, l.text)
	}
	bits = append(bits, shortAgo(w.LastCommit)+" ago")
	style := sMuted
	if w.Dirty > 0 || w.Unpushed != nil && *w.Unpushed > 0 {
		style = sYellow
	}
	return []Seg{{"⌂ ", sMuted}, {w.Repo + "  ", sText}, {w.Branch + "  ", sMuted}, {strings.Join(bits, " · "), style}}
}
