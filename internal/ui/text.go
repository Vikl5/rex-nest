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

// tint paints s in a colour role.
func (p paint) tint(t tint, s string) string {
	return [...]func(string) string{tMuted: p.gray, tText: p.white, tRed: p.red, tGreen: p.green,
		tYellow: p.yellow, tBlue: p.blue, tMagenta: p.purple}[t](s)
}

func (p paint) label(l label) string { return p.tint(l.tint, l.text) }

// textTone is each tone's colour: for the text, and for the bar at the left.
var textTone = map[model.Tone]struct {
	fg, bar int
}{
	model.ToneYou: {221, 221}, model.ToneBroken: {203, 203}, model.ToneReady: {114, 114}, model.ToneBusy: {111, 111},
	model.ToneWaiting: {176, 176}, model.ToneIdle: {244, 240}, model.ToneDone: {114, 65},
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
	toneFg := func(tone model.Tone, s string) string { return c.sgr(fmt.Sprintf("38;5;%d", textTone[tone].fg), s) }

	var out []string
	counts := map[model.Tone]int{}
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
	for _, tw := range toneWords {
		n := counts[tw.tone]
		add(n, toneFg(tw.tone, fmt.Sprintf("%s %d %s", toneGlyph[tw.tone], n, tw.words)))
	}
	n := len(d.ReviewRequests)
	add(n, c.white("◉ "+util.Plural(n, "review request")))
	head := fmt.Sprintf(" %s  %s   %s", c.bold(c.white("NEST")),
		c.gray(util.Plural(len(d.Tickets), "ticket")),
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
			if t.HasPR(w) {
				continue
			}
			var bits []string
			for _, l := range worktreeLabels(w) {
				bits = append(bits, c.label(l))
			}
			if a := c.gray(ago(w.LastCommit)); a != "" {
				bits = append(bits, a)
			}
			line("  " + textPad(c.white(cut(w.Repo, repoW)), repoW) + "  " + c.gray(cut(w.Branch, 34)) + "  " + strings.Join(bits, c.gray(" · ")))
		}
		for _, a := range t.Agents {
			fixed := "  " + textPad(c.label(agentBadge(a)), 13) + " " + c.gray(a.Place+" · "+ago(a.At)) + "  "
			msg := cut(headingRE.ReplaceAllString(a.Message, ""), W-6-textWidth(fixed)-2)
			line(fixed + c.italic(c.gray("“"+msg+"”")))
		}
	}

	if len(d.Loose) > 0 {
		out = append(out, "", c.gray(" "+strings.Repeat("─", W-2)), " "+c.gray("Other agents"))
		for _, a := range d.Loose {
			out = append(out, "   "+textPad(c.label(agentBadge(a)), 13)+" "+c.white(cut(a.Name, 34))+"  "+c.gray(a.Place+" · "+ago(a.At)))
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
		notes = append(notes, c.gray(util.Plural(d.Hidden, "stale ticket")+" hidden (merged or untouched for 7+ days): rex-nest --all"))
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

func textPRRow(c paint, p *hosts.PR, repoW int) string {
	merged := p.IsMerged()
	state := prStateLabel(p)
	var ci, review string
	if merged {
		state.text += " " + ago(p.MergedAt)
	} else {
		ci, review = c.label(ciLabel(util.Str(p.CI))), c.label(reviewLabel(p))
	}
	var deps []string
	if !merged {
		for _, d := range p.Deps {
			if d.Merged != nil && *d.Merged {
				deps = append(deps, c.dim(c.green("✓ after "+d.Name())))
			} else {
				deps = append(deps, c.yellow("⇢ after "+d.Name()))
			}
		}
	}
	row := "  " + textPad(c.white(cut(p.Repo, repoW)), repoW) + "  " + c.gray(fmt.Sprintf("#%-5d", p.Number)) + " " +
		textPad(c.label(state), 14) + " " + textPad(ci, 11) + " " + textPad(review, 13) + " " + strings.Join(deps, " ")
	if merged {
		return c.dim(visible(row))
	}
	return row
}
