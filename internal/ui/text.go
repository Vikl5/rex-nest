package ui

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/Vikl5/rex-nest/internal/config"
	"github.com/Vikl5/rex-nest/internal/hosts"
	"github.com/Vikl5/rex-nest/internal/model"
	"github.com/Vikl5/rex-nest/internal/sources"
	"github.com/Vikl5/rex-nest/internal/util"
)

// IsTerminal reports whether fd is a terminal.
func IsTerminal(fd int) bool {
	var t syscall.Termios
	return ioctl(fd, ioctlGetTermios, unsafe.Pointer(&t)) == nil
}

// paint is the plain output's colours: 256-colour SGR codes, or nothing when
// colour is off.
type paint struct{ on bool }

func (p paint) sgr(code, s string) string {
	if !p.on {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

func (p paint) bold(s string) string   { return p.sgr("1", s) }
func (p paint) dim(s string) string    { return p.sgr("2", s) }
func (p paint) italic(s string) string { return p.sgr("3", s) }
func (p paint) red(s string) string    { return p.sgr("38;5;203", s) }
func (p paint) green(s string) string  { return p.sgr("38;5;114", s) }
func (p paint) yellow(s string) string { return p.sgr("38;5;221", s) }
func (p paint) blue(s string) string   { return p.sgr("38;5;111", s) }
func (p paint) purple(s string) string { return p.sgr("38;5;176", s) }
func (p paint) gray(s string) string   { return p.sgr("38;5;244", s) }
func (p paint) white(s string) string  { return p.sgr("38;5;255", s) }
func (p paint) pill(fg, bg int, s string) string {
	return p.sgr(fmt.Sprintf("1;38;5;%d;48;5;%d", fg, bg), s)
}

// textTone is each tone's colour: for the text, and for the bar at the left.
var textTone = map[string]struct {
	fg, bar int
}{
	"you": {221, 221}, "broken": {203, 203}, "ready": {114, 114}, "busy": {111, 111},
	"waiting": {176, 176}, "idle": {244, 240}, "done": {114, 65},
}

var (
	sgrRE   = regexp.MustCompile(`\x1b\[[0-9;]*m`)
	spaceRE = regexp.MustCompile(`\s+`)
)

func visible(s string) string { return sgrRE.ReplaceAllString(s, "") }
func textWidth(s string) int  { return width(visible(s)) }
func textPad(s string, n int) string {
	return s + strings.Repeat(" ", max(0, n-textWidth(s)))
}

func cut(s string, n int) string {
	chars := []rune(strings.TrimSpace(spaceRE.ReplaceAllString(s, " ")))
	if len(chars) <= n {
		return string(chars)
	}
	return string(chars[:max(0, n-1)]) + "…"
}

func ago(ms int64) string {
	if ms == 0 {
		return ""
	}
	d := time.Now().UnixMilli() - ms
	switch {
	case d < 60_000:
		return "just now"
	case d < 3_600_000:
		return fmt.Sprintf("%dm ago", d/60_000)
	case d < config.Day:
		return fmt.Sprintf("%dh ago", d/3_600_000)
	}
	return fmt.Sprintf("%dd ago", d/config.Day)
}

// Text renders data for the terminal as plain lines, the output of rex-nest
// without --board or --json.
func Text(d *model.Data) string {
	c := paint{on: (IsTerminal(1) || os.Getenv("FORCE_COLOR") != "") && os.Getenv("NO_COLOR") == ""}
	cols := 110
	if IsTerminal(1) {
		cols, _ = size(1)
	}
	W := max(70, min(cols, 140))
	toneFg := func(tone, s string) string { return c.sgr(fmt.Sprintf("38;5;%d", textTone[tone].fg), s) }

	var out []string
	counts := map[string]int{}
	for _, t := range d.Tickets {
		counts[t.Tone]++
	}
	stamp := time.Now().Format("03:04 PM")
	var summary []string
	add := func(n int, s string) {
		if n > 0 {
			summary = append(summary, s)
		}
	}
	add(counts["you"], c.yellow(fmt.Sprintf("◆ %d need you", counts["you"])))
	add(counts["broken"], c.red(fmt.Sprintf("✗ %d broken", counts["broken"])))
	add(counts["ready"], c.green(fmt.Sprintf("✓ %d ready to merge", counts["ready"])))
	add(counts["busy"], c.blue(fmt.Sprintf("◐ %d in progress", counts["busy"])))
	add(counts["waiting"], c.purple(fmt.Sprintf("◌ %d waiting", counts["waiting"])))
	n := len(d.ReviewRequests)
	add(n, c.white(fmt.Sprintf("◉ %d review request%s", n, pick(n > 1, "s", ""))))
	head := fmt.Sprintf(" %s  %s   %s", c.bold(c.white("NEST")),
		c.gray(fmt.Sprintf("%d ticket%s", len(d.Tickets), pick(len(d.Tickets) == 1, "", "s"))),
		strings.Join(summary, c.gray("  ·  ")))
	out = append(out, "", textPad(head, W-6)+c.gray(stamp), c.gray(" "+strings.Repeat("─", W-2)))

	if len(d.Tickets) == 0 {
		out = append(out, "", c.gray("   Nothing active. Try --all."))
	}

	repoW := 8
	for _, t := range d.Tickets {
		for _, p := range t.PRs {
			repoW = max(repoW, width(p.Repo))
		}
		for _, w := range t.Worktrees {
			repoW = max(repoW, width(w.Repo))
		}
	}
	repoW = min(24, repoW)

	for _, t := range d.Tickets {
		bar := "|"
		if c.on {
			bar = fmt.Sprintf("\x1b[38;5;%dm▌\x1b[0m", textTone[t.Tone].bar)
		}
		line := func(s string) { out = append(out, " "+bar+" "+s) }
		pill := ""
		if t.Issue != nil && util.Str(t.Issue.Status) != "" {
			fg, bg := 255, 239
			switch t.Issue.Category {
			case "done":
				fg, bg = 194, 22
			case "doing":
				fg, bg = 195, 25
			}
			pill = c.pill(fg, bg, " "+*t.Issue.Status+" ")
		}
		left := c.bold(toneFg(t.Tone, t.Key)) + "  "
		room := W - 6 - textWidth(left) - textWidth(pill) - 1
		title := cut(model.TitleOf(t), room)
		out = append(out, "")
		line(left + c.bold(c.white(title)) + strings.Repeat(" ", max(1, room-width(title)+1)) + pill)
		line(toneFg(t.Tone, "→") + " " + toneFg(t.Tone, t.Next))

		if t.Issue != nil {
			for _, b := range t.Issue.BlockedBy {
				line("  " + c.yellow("⇢") + " " + c.gray("blocked by") + " " + c.white(b.Key) + " " + c.gray("("+util.Str(b.Status)+")"))
			}
		}
		for _, p := range t.PRs {
			line(textPRRow(c, p, repoW))
		}
		for _, w := range t.Worktrees {
			if hasPR(t, w) {
				continue
			}
			var bits []string
			bits = append(bits, pick(w.Host == "bitbucket", c.blue("bitbucket"), c.gray("no PR")))
			if w.Dirty > 0 {
				bits = append(bits, c.yellow(fmt.Sprintf("✎ %d uncommitted", w.Dirty)))
			}
			if w.Unpushed != nil && *w.Unpushed > 0 {
				bits = append(bits, c.yellow(fmt.Sprintf("↑ %d unpushed", *w.Unpushed)))
			}
			if w.Unpushed == nil {
				bits = append(bits, c.gray("not pushed"))
			}
			if a := c.gray(ago(w.LastCommit)); a != "" {
				bits = append(bits, a)
			}
			line("  " + textPad(c.white(cut(w.Repo, repoW)), repoW) + "  " + c.gray(cut(w.Branch, 34)) + "  " + strings.Join(bits, c.gray(" · ")))
		}
		for _, a := range t.Agents {
			fixed := "  " + textPad(textBadge(c, a), 13) + " " + c.gray(a.Place+" · "+ago(a.At)) + "  "
			msg := cut(headingRE.ReplaceAllString(a.Message, ""), W-6-textWidth(fixed)-2)
			line(fixed + c.italic(c.gray("“"+msg+"”")))
		}
	}

	if len(d.Loose) > 0 {
		out = append(out, "", c.gray(" "+strings.Repeat("─", W-2)), " "+c.gray("Other agents"))
		for _, a := range d.Loose {
			out = append(out, "   "+textPad(textBadge(c, a), 13)+" "+c.white(cut(a.Name, 34))+"  "+c.gray(a.Place+" · "+ago(a.At)))
		}
	}

	if len(d.ReviewRequests) > 0 {
		out = append(out, "", c.gray(" "+strings.Repeat("─", W-2)), " "+c.gray("Waiting for your review"))
		rw := 0
		for _, r := range d.ReviewRequests {
			rw = max(rw, width(r.Repo))
		}
		rw = min(24, rw)
		for _, r := range d.ReviewRequests {
			out = append(out, "   "+textPad(c.white(cut(r.Repo, rw)), rw)+"  "+c.gray(fmt.Sprintf("#%-5d", r.Number))+" "+
				cut(r.Title, W-rw-30)+" "+c.gray("@"+util.Or(r.Author, "?")))
		}
	}

	var notes []string
	for _, e := range d.Errors {
		notes = append(notes, c.red("! "+e))
	}
	if d.Hidden > 0 {
		notes = append(notes, c.gray(fmt.Sprintf("%d stale ticket%s hidden (merged or untouched for 7+ days): rex-nest --all", d.Hidden, pick(d.Hidden > 1, "s", ""))))
	}
	switch {
	case d.TrackerName == "":
		notes = append(notes, c.gray("No issue tracker: set tracker in the config for ticket status and blocked-by links"))
	case d.TrackerSetup != "":
		notes = append(notes, c.gray(d.TrackerName+" off: "+d.TrackerSetup))
	}
	out = append(out, "")
	for _, n := range notes {
		out = append(out, " "+n)
	}
	out = append(out, "")
	return strings.Join(out, "\n")
}

func hasPR(t *model.Ticket, w *sources.Worktree) bool {
	for _, p := range t.PRs {
		if p.Repo == w.Repo && p.Head == w.Branch {
			return true
		}
	}
	return false
}

func textBadge(c paint, a *sources.Agent) string {
	switch {
	case a.State == "needs":
		return c.yellow("◆ needs you")
	case busyRE.MatchString(a.State):
		return c.blue("◐ working")
	case errRE.MatchString(a.State):
		return c.red("✗ error")
	case a.Unread:
		return c.green("● finished")
	}
	return c.gray("○ " + a.State)
}

func textPRRow(c paint, p *hosts.PR, repoW int) string {
	merged := p.State == "MERGED"
	var state, ci, review string
	switch {
	case merged:
		state = c.purple("merged " + ago(p.MergedAt))
	case p.State == "CLOSED":
		state = c.gray("closed")
	case p.Draft:
		state = c.gray("draft")
	case p.Mergeable == "CONFLICTING":
		state = c.red("conflicts")
	case p.MergeState == "BEHIND":
		state = c.yellow("behind")
	default:
		state = c.white("open")
	}
	switch {
	case merged:
		ci = c.dim("")
	case util.Str(p.CI) == "SUCCESS":
		ci = c.green("✓ checks")
	case util.Str(p.CI) == "FAILURE" || util.Str(p.CI) == "ERROR":
		ci = c.red("✗ checks")
	case util.Str(p.CI) == "PENDING" || util.Str(p.CI) == "EXPECTED":
		ci = c.yellow("◌ checks")
	default:
		ci = c.gray("· no checks")
	}
	switch r := util.Str(p.Review); {
	case merged:
		review = ""
	case p.OpenThreads > 0:
		review = c.yellow(fmt.Sprintf("✎ %d comment%s", p.OpenThreads, plural(p.OpenThreads)))
	case r == "APPROVED":
		review = c.green("✓ approved")
	case r == "CHANGES_REQUESTED":
		review = c.red("✗ changes")
	case r == "REVIEW_REQUIRED":
		review = c.gray("◌ in review")
	default:
		review = c.gray("· no review")
	}
	var deps []string
	if !merged {
		for _, d := range p.Deps {
			name := d.Branch
			if d.Number != 0 {
				name = fmt.Sprintf("%s #%d", d.Repo, d.Number)
			}
			if d.Merged != nil && *d.Merged {
				deps = append(deps, c.dim(c.green("✓ after "+name)))
			} else {
				deps = append(deps, c.yellow("⇢ after "+name))
			}
		}
	}
	row := "  " + textPad(c.white(cut(p.Repo, repoW)), repoW) + "  " + c.gray(fmt.Sprintf("#%-5d", p.Number)) + " " +
		textPad(state, 14) + " " + textPad(ci, 11) + " " + textPad(review, 13) + " " + strings.Join(deps, " ")
	if merged {
		return c.dim(visible(row))
	}
	return row
}
