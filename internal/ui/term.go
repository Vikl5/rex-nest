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

// toneStyle is the plain and the bold style of each tone.
var toneStyle = map[string][2]Style{
	"review":  {sCyan, bCyan},
	"you":     {sYellow, bYellow},
	"broken":  {sRed, bRed},
	"ready":   {sGreen, bGreen},
	"busy":    {sBlue, bBlue},
	"waiting": {sMagenta, bMagenta},
	"idle":    {sMuted, sBold},
	"done":    {sGreen, bGreen},
}

type column struct {
	title string
	tones []string
	style Style
}

var columns = []column{
	{"NEEDS YOU", []string{"you", "broken"}, bYellow},
	{"TO REVIEW", []string{"review"}, bCyan},
	{"READY TO MERGE", []string{"ready"}, bGreen},
	{"IN PROGRESS", []string{"busy"}, bBlue},
	{"WAITING", []string{"waiting"}, bMagenta},
	{"UP NEXT", []string{"idle", "done"}, bMuted},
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

func lastTouched(t *model.Ticket) int64 {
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

func pad(s string, n int) string { return s + strings.Repeat(" ", max(0, n-width(s))) }

func ciSeg(ci string) Seg {
	switch ci {
	case "SUCCESS":
		return Seg{"✓ checks", sGreen}
	case "FAILURE", "ERROR":
		return Seg{"✗ checks", sRed}
	case "PENDING", "EXPECTED":
		return Seg{"◌ checks", sYellow}
	}
	return Seg{"· no checks", sMuted}
}

func prRow(p *hosts.PR, repoW int) []Seg {
	state := Seg{"open", sText}
	switch {
	case p.State == "MERGED":
		state = Seg{"merged", sMagenta}
	case p.State == "CLOSED":
		state = Seg{"closed", sMuted}
	case p.Draft:
		state = Seg{"draft", sMuted}
	case p.Mergeable == "CONFLICTING":
		state = Seg{"conflicts", sRed}
	case p.MergeState == "BEHIND":
		state = Seg{"behind", sYellow}
	}
	ci, review := Seg{}, Seg{}
	if p.State != "MERGED" {
		ci = ciSeg(util.Str(p.CI))
		switch r := util.Str(p.Review); {
		case p.OpenThreads > 0:
			review = Seg{fmt.Sprintf("✎ %d comment%s", p.OpenThreads, plural(p.OpenThreads)), sYellow}
		case r == "APPROVED":
			review = Seg{"✓ approved", sGreen}
		case r == "CHANGES_REQUESTED":
			review = Seg{"✗ changes", sRed}
		case r == "REVIEW_REQUIRED":
			review = Seg{"◌ in review", sMuted}
		default:
			review = Seg{"· no review", sMuted}
		}
	}
	row := []Seg{
		{"⎇ ", sMuted},
		{pad(p.Repo, repoW), sText},
		{pad(fmt.Sprintf(" #%d", p.Number), 8), sMuted},
		{pad(state.Text, 11), state.Style},
		{pad(ci.Text, 12), ci.Style},
		{pad(review.Text, 14), review.Style},
	}
	if p.State != "MERGED" {
		for _, d := range p.Deps {
			name := d.Branch
			if d.Number != 0 {
				name = fmt.Sprintf("%s #%d", d.Repo, d.Number)
			}
			if d.Merged != nil && *d.Merged {
				row = append(row, Seg{"  ✓ after " + name, sMuted})
			} else {
				row = append(row, Seg{"  ⇢ after " + name, sYellow})
			}
		}
	}
	return row
}

func plural(n int) string {
	if n > 1 {
		return "s"
	}
	return ""
}

var (
	busyRE    = regexp.MustCompile(`work|busy|run|think`)
	errRE     = regexp.MustCompile(`err|fail`)
	headingRE = regexp.MustCompile(`^#+\s*`)
	spacesRE  = regexp.MustCompile(`\s+`)
)

func agentRow(a *sources.Agent) []Seg {
	badge := Seg{"○ " + a.State, sMuted}
	switch {
	case a.State == "needs":
		badge = Seg{"◆ needs you", sYellow}
	case busyRE.MatchString(a.State):
		badge = Seg{"◐ working", sBlue}
	case errRE.MatchString(a.State):
		badge = Seg{"✗ error", sRed}
	case a.Unread:
		badge = Seg{"● finished", sGreen}
	}
	msg := spacesRE.ReplaceAllString(headingRE.ReplaceAllString(a.Message, ""), " ")
	what := a.Name
	if msg != "" {
		what = "“" + msg + "”"
	}
	return []Seg{
		{"◇ ", sMuted},
		{pad(badge.Text, 14), badge.Style},
		{fmt.Sprintf("%s · %s ago   ", a.Place, shortAgo(a.At)), sMuted},
		{what, sText},
	}
}

func worktreeRow(w *sources.Worktree) []Seg {
	var bits []string
	if w.Host == "bitbucket" {
		bits = append(bits, "bitbucket")
	} else {
		bits = append(bits, "no PR")
	}
	if w.Dirty > 0 {
		bits = append(bits, fmt.Sprintf("✎ %d uncommitted", w.Dirty))
	}
	switch {
	case w.Unpushed == nil:
		bits = append(bits, "not pushed")
	case *w.Unpushed > 0:
		bits = append(bits, fmt.Sprintf("↑ %d unpushed", *w.Unpushed))
	}
	bits = append(bits, shortAgo(w.LastCommit)+" ago")
	style := sMuted
	if w.Dirty > 0 || w.Unpushed != nil && *w.Unpushed > 0 {
		style = sYellow
	}
	return []Seg{{"⌂ ", sMuted}, {w.Repo + "  ", sText}, {w.Branch + "  ", sMuted}, {strings.Join(bits, " · "), style}}
}
