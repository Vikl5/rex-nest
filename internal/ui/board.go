package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	rexnest "github.com/Vikl5/rex-nest"
	"github.com/Vikl5/rex-nest/internal/config"
	"github.com/Vikl5/rex-nest/internal/hosts"
	"github.com/Vikl5/rex-nest/internal/model"
	"github.com/Vikl5/rex-nest/internal/sources"
	"github.com/Vikl5/rex-nest/internal/trackers"
	"github.com/Vikl5/rex-nest/internal/util"
)

// view names one of the board's views.
type view string

const (
	viewAgents view = "agents"
	viewBoard  view = "board"
	viewGraph  view = "graph" // Dependencies
	viewSetup  view = "setup"
)

// viewInfo is a view and its name on screen.
type viewInfo struct {
	key   view
	label string
}

// views lists the views in the order of their number keys.
var views = []viewInfo{{viewAgents, "Agents"}, {viewBoard, "Board"}, {viewGraph, "Dependencies"}, {viewSetup, "Setup"}}

// itemKind says what an item is.
type itemKind int

const (
	kindTicket itemKind = iota // a ticket, on the Board view or in the graph
	kindReview                 // a review request
	kindAgent                  // an agent, in the Agents view
	kindPR                     // an open PR, in the Agents view
	kindNode                   // a ticket in the graph that isn't on the board
)

// item is one selectable thing: a ticket, a review request, an agent, an open
// PR in the Agents view, or a ticket node in the graph.
type item struct {
	kind   itemKind
	key    string
	tone   model.Tone
	t      *model.Ticket
	r      *hosts.ReviewRequest
	a      *sources.Agent
	p      *hosts.PR
	linked []*sources.Agent
	group  *agentGroup
	node   *trackers.Child
}

type hit struct {
	key            string
	x0, x1, y0, y1 int
}

// board is the board's state. Only the loop in Run touches it; work done in
// the background hands its result back to the loop with post.
type board struct {
	ctx              context.Context // ends when the board quits or restarts
	model            *model.Model
	cfg              *config.Config
	demo             bool
	rexSession       string
	data             *model.Data
	refreshing       bool
	othersRefreshing bool
	view             view
	selKey           string // Board view
	agentKey         string // Agents view
	nodeKey          string // Dependencies view
	epicKey          string
	scroll           []int
	agentScroll      int
	showIdle         bool
	query            string
	typing           bool
	layout           *layout
	hits             []hit
	lastClick        time.Time
	lastHit          string
	flash            string
	flashStyle       Style
	flashUntil       time.Time
	poke             func(after time.Duration) // asks the loop to draw again later
	post             func(func())              // runs a function on the loop, then draws
	gfx              *gfx
	size             string
	w, h             int
	every            time.Duration // how old data may get before a refresh
	startedWith      string        // the settings files' times when the board started
	lastReport       string
	live             live
	setup            *setupView
	quit             func()
	restart          func()
}

// Run shows the board until the user quits. Background work stops when ctx
// ends or the board quits.
func Run(ctx context.Context, m *model.Model, cfg *config.Config) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	b := &board{ctx: ctx, model: m, cfg: cfg, demo: cfg.Demo, view: viewAgents, scroll: make([]int, len(columns)), gfx: newGfx()}
	b.every = time.Duration(cfg.Refresh) * time.Second
	if cfg.Watch {
		b.every = time.Duration(cfg.WatchSecs) * time.Second
	}
	switch {
	case cfg.Setup || !cfg.HasConfig && !cfg.Demo:
		b.view = viewSetup
	case slices.ContainsFunc(views, func(v viewInfo) bool { return v.key == view(cfg.View) }):
		b.view = view(cfg.View)
	}
	var demo *model.Data
	if cfg.Demo {
		var err error
		if demo, err = model.LoadDemo(rexnest.DemoJSON); err != nil {
			return err
		}
	}

	fd := int(os.Stdin.Fd())
	restore, err := makeRaw(fd)
	if err != nil {
		return fmt.Errorf("raw mode: %w", err)
	}
	out := os.Stdout
	out.WriteString("\x1b[?1049h\x1b[?25l\x1b[?1000h\x1b[?1006h\x1b[2J")
	// Ask for the palette, the default colours and kitty graphics support.
	out.WriteString("\x1b]4;1;?\x1b\\\x1b]4;2;?\x1b\\\x1b]4;3;?\x1b\\\x1b]4;4;?\x1b\\\x1b]4;5;?\x1b\\\x1b]4;6;?\x1b\\\x1b]4;8;?\x1b\\\x1b]10;?\x1b\\\x1b]11;?\x1b\\")
	out.WriteString("\x1b_Gi=31,s=1,v=1,a=q,t=d,f=24;AAAA\x1b\\")
	probe := func() { out.WriteString("\x1b[16t\x1b[14t") }
	probe()

	b.w, b.h = size(fd)
	if s, err := util.Run(ctx, 5*time.Second, sources.RexBin(), "whoami", "--json"); err == nil {
		var who struct {
			SessionID string `json:"session_id"`
		}
		if json.Unmarshal([]byte(s), &who) == nil {
			b.rexSession = who.SessionID
		}
	}

	// Every input arrives on a channel, and one loop handles them in turn, so
	// the state needs no locks.
	events := make(chan event)
	go readInput(events)
	resized := make(chan os.Signal, 1)
	signal.Notify(resized, syscall.SIGWINCH)
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT)
	calls := make(chan func(), 64)
	b.post = func(f func()) { go func() { calls <- f }() }
	redraw := make(chan struct{}, 1)
	var later *time.Timer
	b.poke = func(after time.Duration) {
		if later != nil {
			later.Stop()
		}
		later = time.AfterFunc(after, func() {
			select {
			case redraw <- struct{}{}:
			default:
			}
		})
	}
	agentEvents := make(chan sources.AgentEvent, 64)
	b.setup = newSetupView(b)

	// done ends the loop: quitting restores the terminal; restarting leaves
	// the screen as it is for the board that takes over.
	type ending struct{ restart bool }
	var end *ending
	b.quit = func() { end = &ending{} }
	b.restart = func() { end = &ending{restart: true} }

	b.startedWith = settingsTimes(cfg)
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	shared := time.NewTicker(500 * time.Millisecond)
	defer shared.Stop()
	var sharedSeen time.Time

	if b.view == viewSetup {
		b.setup.open()
	}
	if b.demo {
		b.apply(demo, false)
	} else {
		sources.WatchAgents(ctx, os.Getenv("REX_BLOCK"), agentEvents)
		b.draw()
		b.tick()
	}
	b.draw()

	for end == nil {
		select {
		case e, ok := <-events:
			if !ok {
				b.quit()
				continue
			}
			switch e.kind {
			case evReply:
				if b.onReply(e) {
					b.poke(30 * time.Millisecond) // replies come in bursts; draw once after
				}
				continue
			case evMouse:
				b.onMouse(e)
			default:
				b.onKey(e.key)
			}
		case <-resized:
			b.w, b.h = size(fd)
			b.gfx.cw = 0
			probe()
		case f := <-calls:
			f()
		case ev := <-agentEvents:
			b.onAgentEvent(ev)
			continue
		case <-ticker.C:
			if b.demo {
				continue
			}
			b.tick()
			probe()
		case <-shared.C:
			if b.demo {
				continue
			}
			// Another board wrote new data: show it.
			if t := sharedTime(cfg); !t.Equal(sharedSeen) {
				sharedSeen = t
				if d := readShared(cfg); d != nil {
					b.apply(d, false)
				}
			}
			continue
		case <-redraw:
		case <-stop:
			b.quit()
			continue
		}
		if end == nil {
			b.draw()
		}
	}

	cancel() // stop watching agents and any refresh still running
	dropLock(cfg)
	if end.restart {
		out.WriteString("\x1b_Ga=d,d=A,q=2\x1b\\")
		restore()
		if code, _ := strconv.Atoi(os.Getenv("REX_NEST_RESTART")); code != 0 {
			os.Exit(code)
		}
		// Run by hand there's no loop around the board, so it starts again in place.
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		argv := []string{os.Args[0], "--board"}
		for _, a := range os.Args[1:] {
			if a != "--setup" && a != "--board" && a != "-b" {
				argv = append(argv, a)
			}
		}
		return syscall.Exec(exe, argv, os.Environ())
	}
	out.WriteString(osc("state=clear") + "\x1b_Ga=d,d=A,q=2\x1b\\\x1b[?1006l\x1b[?1000l\x1b[?25h\x1b[?1049l")
	restore()
	return nil
}

// settingsTimes identifies the settings the board started with: the
// modification times of the config and env files. A save changes them, and
// the board restarts to read them again.
func settingsTimes(cfg *config.Config) string {
	var parts []string
	for _, f := range []string{cfg.File, cfg.EnvFile} {
		var t int64
		if info, err := os.Stat(f); err == nil {
			t = info.ModTime().UnixNano()
		}
		parts = append(parts, strconv.FormatInt(t, 10))
	}
	return strings.Join(parts, ",")
}

// tick runs every five seconds: it restarts after a settings change, picks
// up data another board shared, and refreshes when the data is old.
func (b *board) tick() {
	if settingsTimes(b.cfg) != b.startedWith && !b.setup.editing() {
		b.restart()
		return
	}
	if d := readShared(b.cfg); d != nil {
		b.apply(d, false)
	}
	b.othersRefreshing = !b.refreshing && lockHolder(b.cfg) != 0
	if b.data == nil || time.Since(time.UnixMilli(b.data.At)) > b.every {
		b.refresh(false)
	}
}

// refresh collects new data in the background, unless another board holds the
// refresh lock; that board shares its data when it's done.
func (b *board) refresh(force bool) {
	if b.demo {
		if force {
			b.say("Demo data; nothing to refresh", sBlue)
		}
		return
	}
	if b.refreshing {
		return
	}
	if !takeLock(b.cfg) {
		if force {
			b.say("Another board is refreshing; this one updates when it's done", sBlue)
		}
		return
	}
	b.refreshing = true
	prev := b.data
	go func() {
		d := b.model.Collect(b.ctx, prev)
		b.post(func() {
			d.At = time.Now().UnixMilli()
			d.Settings = b.startedWith
			writeShared(b.cfg, d)
			b.apply(d, true)
			b.model.Cache(d)
			dropLock(b.cfg)
			b.refreshing = false
		})
	}()
}

// apply shows new data, from this board or another one.
func (b *board) apply(d *model.Data, mine bool) {
	if d == nil || d.Tickets == nil || b.data != nil && d.At <= b.data.At {
		return
	}
	// Data a board built under other settings, such as before a save, is
	// ignored; this board refreshes with its own.
	if !b.demo && d.Settings != b.startedWith {
		return
	}
	prev := b.data
	b.data = d
	b.report(d)
	if mine {
		b.notify(prev)
	}
	b.setup.onData()
	// Agents changed after this data was collected: read them again.
	if b.live.lastEvent > d.At {
		b.liveAgents()
	}
}

func (b *board) onSearchKey(k string) {
	switch {
	case k == "\x1b":
		b.typing, b.query = false, ""
	case k == "\r" || k == "\n":
		b.typing = false
	case k == "\x7f" || k == "\b":
		if r := []rune(b.query); len(r) > 0 {
			b.query = string(r[:len(r)-1])
		}
	case k == "\x15":
		b.query = ""
	case strings.HasPrefix(k, "\x1b["):
		b.onNav(k)
		return
	case k >= " ":
		b.query += k
	}
	b.agentKey, b.agentScroll = "", 0
}

func (b *board) onKey(k string) {
	switch {
	case k == "\x03":
		b.quit()
	case b.typing:
		b.onSearchKey(k)
	case b.view == viewSetup && b.setup.key(k):
	case k == "/":
		b.setView(viewAgents)
		b.typing = true
	case k == "\x1b" && b.query != "":
		b.query = ""
	case k == "q":
		b.quit()
	case k == "\x1b":
		b.rexDo("rex_nest_toggle", nil)
	default:
		b.onNav(k)
	}
}

func (b *board) onNav(k string) {
	switch k {
	case "\x1b[D", "h", "\x1b[Z":
		b.move(-1, 0)
	case "\x1b[C", "l", "\t":
		b.move(1, 0)
	case "\x1b[A", "k":
		b.move(0, -1)
	case "\x1b[B", "j":
		b.move(0, 1)
	case "\r", "\n", "o", "a", "w", "i":
		b.act(map[string]string{"\r": "menu", "\n": "menu", "o": "pr", "a": "agent", "w": "worktree", "i": "issue"}[k])
	case "g":
		b.toggleView()
	case "e":
		b.nextEpic()
	case "z":
		if b.view == viewAgents {
			b.showIdle = !b.showIdle
		}
	case "r":
		b.refresh(true)
	default:
		if len(k) == 1 && k[0] >= '1' && int(k[0]-'0') <= len(views) {
			b.setView(views[k[0]-'1'].key)
		}
	}
}

func (b *board) onMouse(e event) {
	btn, _ := strconv.Atoi(e.m[1])
	x, _ := strconv.Atoi(e.m[2])
	y, _ := strconv.Atoi(e.m[3])
	switch {
	case btn == 64 || btn == 65: // the wheel
		if dy := pick(btn == 64, -1, 1); b.view == viewSetup {
			b.setup.move(dy)
		} else {
			b.move(0, dy)
		}
		return
	case btn != 0 || e.m[4] != "M":
		return
	}
	i := slices.IndexFunc(b.hits, func(h hit) bool { return x-1 >= h.x0 && x-1 <= h.x1 && y-1 >= h.y0 && y-1 <= h.y1 })
	if i < 0 {
		return
	}
	key := b.hits[i].key
	if b.view == viewSetup {
		again := key == b.lastHit && time.Since(b.lastClick) < 400*time.Millisecond
		b.lastClick, b.lastHit = time.Now(), key
		b.setup.click(strings.TrimPrefix(key, "setup:"), again)
		return
	}
	field := map[view]*string{viewGraph: &b.nodeKey, viewAgents: &b.agentKey, viewBoard: &b.selKey}[b.view]
	again := key == *field && time.Since(b.lastClick) < 400*time.Millisecond
	b.lastClick = time.Now()
	*field = key
	if again {
		b.draw()
		b.act("menu")
	}
}

// say shows a short message in the header for three seconds.
func (b *board) say(text string, style Style) {
	b.flash, b.flashStyle, b.flashUntil = text, style, time.Now().Add(3*time.Second)
	b.poke(3100 * time.Millisecond)
}

type eventKind int

const (
	evKey eventKind = iota
	evMouse
	evReply
)

type event struct {
	kind eventKind
	key  string
	m    []string // submatches of inputRE for mouse events and replies
}

// inputRE splits terminal input into mouse events, the terminal's replies to
// our queries, arrow keys and single characters.
var inputRE = regexp.MustCompile(`(?i)\x1b\[<(\d+);(\d+);(\d+)([Mm])|\x1b\[(\d+);(\d+);(\d+)t|\x1b\](\d+)(?:;(\d+))?;rgb:([0-9a-f]+)/([0-9a-f]+)/([0-9a-f]+)(?:\x07|\x1b\\)|\x1b_G([^\x1b]*)\x1b\\|\x1b\[[A-DZ]|\x1b|[\s\S]`)

var kittyOK = regexp.MustCompile(`i=31\b`)

func readInput(out chan<- event) {
	buf := make([]byte, 4096)
	for {
		n, err := os.Stdin.Read(buf)
		if err != nil {
			close(out)
			return
		}
		for _, m := range inputRE.FindAllStringSubmatch(string(buf[:n]), -1) {
			switch {
			case m[1] != "":
				out <- event{kind: evMouse, m: m}
			case m[5] != "" || m[8] != "" || m[13] != "":
				out <- event{kind: evReply, m: m}
			default:
				out <- event{kind: evKey, key: m[0]}
			}
		}
	}
}

// onReply records the cell size, a colour or kitty support, and reports
// whether anything changed.
func (b *board) onReply(e event) bool {
	m, g := e.m, b.gfx
	num := func(s string) int { n, _ := strconv.Atoi(s); return n }
	hex := func(h string) float64 { n, _ := strconv.ParseUint(h[:min(2, len(h))], 16, 8); return float64(n) }
	switch {
	case m[5] == "6":
		if g.ch == num(m[6]) && g.cw == num(m[7]) {
			return false
		}
		g.ch, g.cw = num(m[6]), num(m[7])
	case m[5] == "4" && g.cw == 0 && b.w > 0:
		g.ch, g.cw = num(m[6])/b.h, num(m[7])/b.w
	case m[8] != "":
		key := map[string]string{"10": "fg", "11": "bg"}[m[8]]
		if m[8] == "4" {
			key = m[9]
		}
		c := rgb(hex(m[10]), hex(m[11]), hex(m[12]))
		if g.colors[key] == c {
			return false
		}
		g.colors[key] = c
	case m[13] != "" && kittyOK.MatchString(m[13]) && strings.HasSuffix(m[13], ";OK"):
		g.ok = true
	default:
		return false
	}
	return true
}

func (b *board) trackerName() string {
	if b.data != nil && b.data.TrackerName != "" {
		return b.data.TrackerName
	}
	return "issue"
}

// detached starts a command and doesn't wait for it.
func (b *board) detached(name string, args ...string) {
	cmd := exec.Command(name, args...)
	if err := cmd.Start(); err != nil {
		b.say("! "+name+": "+err.Error(), sRed)
		return
	}
	go cmd.Wait()
}

// openURL opens url on the machine of the Rex client showing the board, which
// may not be the machine the board runs on.
func (b *board) openURL(url string) {
	b.detached(sources.RexBin(), "open", "--", url)
}

// rexDo runs one of the plugin's actions in init.lua.
func (b *board) rexDo(action string, params [][2]string) {
	args := []string{"do", action}
	for _, p := range append(params, [2]string{"session_id", b.rexSession}) {
		if p[1] != "" {
			args = append(args, p[0]+"="+p[1])
		}
	}
	b.detached(sources.RexBin(), args...)
}

func (b *board) openIssue(url *string) {
	switch {
	case url != nil:
		b.openURL(*url)
	case b.data != nil && b.data.TrackerName != "":
		b.say("No "+b.trackerName()+" link for this ticket", sYellow)
	default:
		b.say("No issue tracker configured; set tracker in the config", sYellow)
	}
}

func (b *board) goToAgent(a *sources.Agent) {
	b.rexDo("rex_nest_agent", [][2]string{{"target_session", a.SessionID}, {"window_id", a.WindowID}, {"block_id", a.BlockID}})
}

// act runs what a key asks for on the selected item.
func (b *board) act(what string) {
	sel := b.selected()
	if sel == nil {
		return
	}
	switch sel.kind {
	case kindPR:
		switch {
		case what == "pr" || what == "menu" && sel.a == nil:
			b.openURL(sel.p.URL)
		case what == "issue":
			b.openIssue(sel.t.URL)
		case what == "menu" || what == "agent":
			if sel.a == nil {
				b.say("No agent session mentions this PR", sYellow)
			} else {
				b.goToAgent(sel.a)
			}
		}
		return
	case kindNode:
		if what == "menu" || what == "issue" {
			b.openIssue(sel.node.URL)
		} else {
			b.say(sel.key+" has no PR, worktree or agent", sYellow)
		}
		return
	case kindReview, kindAgent:
		switch {
		case sel.kind == kindReview && (what == "menu" || what == "pr"):
			b.openURL(sel.r.URL)
		case sel.kind == kindAgent && (what == "menu" || what == "agent"):
			b.goToAgent(sel.a)
		default:
			b.say("That key is for tickets", sYellow)
		}
		return
	}
	t := sel.t
	switch what {
	case "menu":
		b.rexDo("rex_nest_ticket", [][2]string{{"key", t.Key}})
	case "issue":
		b.openIssue(t.URL)
	case "pr":
		list := util.Filter(t.PRs, (*hosts.PR).IsOpen)
		if len(list) == 0 {
			list = t.PRs
		}
		switch len(list) {
		case 0:
			b.say(t.Key+" has no PR yet", sYellow)
		case 1:
			b.openURL(list[0].URL)
		default:
			b.rexDo("rex_nest_ticket", [][2]string{{"key", t.Key}})
		}
	case "agent":
		if len(t.Agents) == 0 {
			b.say(t.Key+" has no agent", sYellow)
		} else {
			b.goToAgent(t.Agents[0])
		}
	case "worktree":
		switch len(t.Worktrees) {
		case 0:
			b.say(t.Key+" has no worktree", sYellow)
		case 1:
			b.rexDo("rex_nest_worktree", [][2]string{{"path", t.Worktrees[0].Path}, {"repo", t.Worktrees[0].Repo}})
		default:
			b.rexDo("rex_nest_ticket", [][2]string{{"key", t.Key}})
		}
	}
}

func (b *board) ticketByKey(k string) *model.Ticket {
	if b.data == nil || k == "" {
		return nil
	}
	t, _ := util.First(b.data.Tickets, func(t *model.Ticket) bool { return t.Key == k })
	return t
}

func (b *board) items() []*item { return itemsOf(b.data) }

// itemsOf lists the Board view's cards for d: the tickets, then the review requests.
func itemsOf(d *model.Data) []*item {
	if d == nil {
		return nil
	}
	var out []*item
	for _, t := range d.Tickets {
		out = append(out, &item{kind: kindTicket, key: t.Key, tone: t.Tone, t: t})
	}
	for i := range d.ReviewRequests {
		r := &d.ReviewRequests[i]
		out = append(out, &item{kind: kindReview, key: "review:" + r.URL, tone: toneReview, r: r})
	}
	return out
}

func (b *board) groups() [][]*item {
	all := b.items()
	g := make([][]*item, len(columns))
	for c, col := range columns {
		g[c] = []*item{}
		for _, it := range all {
			if slices.Contains(col.tones, it.tone) {
				g[c] = append(g[c], it)
			}
		}
	}
	return g
}

// position finds the selected card, or selects the first one.
func (b *board) position() (g [][]*item, c, i int) {
	g = b.groups()
	for c := range g {
		if i := slices.IndexFunc(g[c], func(it *item) bool { return it.key == b.selKey }); i >= 0 {
			return g, c, i
		}
	}
	c = slices.IndexFunc(g, func(list []*item) bool { return len(list) > 0 })
	if c >= 0 {
		b.selKey = g[c][0].key
	}
	return g, max(c, 0), 0
}

func (b *board) selected() *item {
	switch b.view {
	case viewSetup:
		return nil
	case viewAgents:
		list := b.agentList()
		if i := slices.IndexFunc(list, func(it *item) bool { return it.key == b.agentKey }); i >= 0 {
			return list[i]
		}
		if len(list) > 0 {
			b.agentKey = list[0].key
			return list[0]
		}
		return nil
	case viewGraph:
		if t := b.ticketByKey(b.nodeKey); t != nil {
			return &item{kind: kindTicket, key: t.Key, tone: t.Tone, t: t}
		}
		if e := b.currentEpic(); e != nil {
			for i := range e.Children {
				if c := &e.Children[i]; c.Key == b.nodeKey {
					return &item{kind: kindNode, key: c.Key, node: c}
				}
			}
		}
		return nil
	}
	items := b.items()
	if i := slices.IndexFunc(items, func(it *item) bool { return it.key == b.selKey }); i >= 0 {
		return items[i]
	}
	return nil
}

func (b *board) move(dx, dy int) {
	switch b.view {
	case viewAgents:
		b.moveAgents(dx, dy)
	case viewGraph:
		b.moveGraph(dx, dy)
	default:
		b.moveBoard(dx, dy)
	}
}

func (b *board) moveBoard(dc, di int) {
	g, c, i := b.position()
	if !slices.ContainsFunc(g, func(l []*item) bool { return len(l) > 0 }) {
		return
	}
	if dc != 0 {
		nc := c
		for {
			nc = (nc + dc + len(g)) % len(g)
			if len(g[nc]) > 0 {
				break
			}
		}
		b.selKey = g[nc][min(i, len(g[nc])-1)].key
		return
	}
	list := g[c]
	b.selKey = list[max(0, min(len(list)-1, i+di))].key
}

// moveGraph goes to the nearest node in the direction, preferring nodes in line.
func (b *board) moveGraph(dx, dy int) {
	if b.layout == nil {
		return
	}
	var cur *node
	for _, n := range b.layout.nodes {
		if n.key == b.nodeKey {
			cur = n
		}
	}
	if cur == nil {
		return
	}
	centre := func(n *node) (float64, float64) {
		return float64(n.x) + float64(n.w)/2, float64(n.y) + float64(n.h)/2
	}
	cx, cy := centre(cur)
	var best *node
	bestScore := 0.0
	for _, n := range b.layout.nodes {
		if n == cur {
			continue
		}
		nx, ny := centre(n)
		primary, side := (ny-cy)*float64(dy), nx-cx
		if dx != 0 {
			primary, side = (nx-cx)*float64(dx), ny-cy
		}
		if primary <= 0 {
			continue
		}
		if score := primary + 3*max(side, -side); best == nil || score < bestScore {
			best, bestScore = n, score
		}
	}
	if best != nil {
		b.nodeKey = best.key
	}
}

func (b *board) moveAgents(dx, dy int) {
	var groups []groupItems
	var list []*item
	for _, g := range b.agentItems() {
		if len(g.items) > 0 {
			groups = append(groups, g)
			list = append(list, g.items...)
		}
	}
	if len(list) == 0 {
		return
	}
	i := max(0, slices.IndexFunc(list, func(it *item) bool { return it.key == b.agentKey }))
	if dy != 0 {
		b.agentKey = list[max(0, min(len(list)-1, i+dy))].key
		return
	}
	gi := slices.IndexFunc(groups, func(g groupItems) bool {
		return slices.ContainsFunc(g.items, func(it *item) bool { return it.key == list[i].key })
	})
	b.agentKey = groups[(gi+dx+len(groups))%len(groups)].items[0].key
}

// enterGraph opens the graph on the epic of the selected ticket.
func (b *board) enterGraph() bool {
	if len(b.epics()) == 0 {
		b.say("No epic with child tickets among the active tickets", sYellow)
		return false
	}
	if t := b.ticketByKey(b.selKey); t != nil && t.Issue != nil {
		key := pick(t.Issue.IsEpic, t.Key, t.Issue.Parent)
		if slices.ContainsFunc(b.epics(), func(e trackers.Epic) bool { return e.Key == key }) {
			b.epicKey = key
		}
	}
	b.nodeKey = ""
	if slices.ContainsFunc(b.currentEpic().Children, func(c trackers.Child) bool { return c.Key == b.selKey }) {
		b.nodeKey = b.selKey
	}
	return true
}

func (b *board) setView(v view) {
	if v == b.view {
		return
	}
	if v == viewSetup {
		b.setup.open()
	}
	if v == viewGraph && !b.enterGraph() {
		return
	}
	if b.view == viewGraph && v == viewBoard && b.ticketByKey(b.nodeKey) != nil {
		b.selKey = b.nodeKey
	}
	b.view = v
}

func (b *board) toggleView() {
	if b.view == viewGraph {
		b.setView(viewBoard)
	} else if b.enterGraph() {
		b.view = viewGraph
	}
}

func (b *board) nextEpic() {
	list := b.epics()
	if b.view != viewGraph || len(list) < 2 {
		return
	}
	cur := b.currentEpic().Key
	i := slices.IndexFunc(list, func(e trackers.Epic) bool { return e.Key == cur })
	b.epicKey, b.nodeKey = list[(i+1)%len(list)].Key, ""
}

// draw writes the screen in one go and sends only the images that changed.
func (b *board) draw() {
	lines, images := b.render()
	var out strings.Builder
	out.WriteString("\x1b[?2026h")
	if size := fmt.Sprintf("%dx%d", b.w, b.h); size != b.size {
		b.size = size
		out.WriteString("\x1b_Ga=d,d=A,q=2\x1b\\")
		clear(b.gfx.shown)
	}
	want := map[int]string{}
	for _, im := range images {
		want[im.id] = im.sig
	}
	for id, sig := range b.gfx.shown {
		if want[id] != sig {
			out.WriteString(kittyDelete(id))
			delete(b.gfx.shown, id)
		}
	}
	out.WriteString("\x1b[H" + strings.Join(lines, "\r\n"))
	for _, im := range images {
		if _, ok := b.gfx.shown[im.id]; ok {
			continue
		}
		out.WriteString(kittyImage(im.id, im.col, im.row, im.cols, im.rows, im.z, im.paint()))
		b.gfx.shown[im.id] = im.sig
	}
	out.WriteString("\x1b[?2026l")
	os.Stdout.WriteString(out.String())
}

func (b *board) render() ([]string, []image) {
	W, H := b.w, b.h
	var lines []string
	var images []image
	b.hits = nil
	if W < 70 || H < 24 {
		for y := range H {
			lines = append(lines, pick(y == H/2, fit([]Seg{{"  Make the pane bigger to see the board", sMuted}}, W), strings.Repeat(" ", W)))
		}
		return lines, nil
	}
	d := b.data
	all := b.items()
	count := func(tones ...model.Tone) int {
		n := 0
		for _, it := range all {
			if slices.Contains(tones, it.tone) {
				n++
			}
		}
		return n
	}

	var chips []Seg
	chip := func(n int, label string, style Style) {
		if n > 0 {
			chips = append(chips, Seg{strings.Replace(label, "#", strconv.Itoa(n), 1), style}, Seg{"     ", ""})
		}
	}
	groups := b.agentItems()
	agentsIn := func(title string) int {
		for _, g := range groups {
			if g.g.title == title {
				return len(g.items)
			}
		}
		return 0
	}
	if b.view == viewSetup {
		chips = append(chips, b.setup.chips()...)
	} else if b.view == viewAgents {
		chip(agentsIn("NEEDS YOU"), "◆ # need you", bYellow)
		chip(agentsIn("ERROR"), "✗ # error", bRed)
		chip(agentsIn("WORKING"), "◐ # working", bBlue)
		chip(agentsIn("YOUR OPEN PRS"), "⎇ # open PRs", bGreen)
		chip(agentsIn("FINISHED"), "● # finished", bGreen)
		chip(agentsIn("IDLE"), "○ # idle", sMuted)
		if d != nil && len(chips) == 0 && b.query == "" {
			chips = append(chips, Seg{"No agents running in Rex.", sMuted}, Seg{"     ", ""})
		}
		if b.typing || b.query != "" {
			n := len(b.agentList())
			chips = []Seg{{"/ ", bCyan}, {b.query, sBold}, {pick(b.typing, "▏", ""), sCyan},
				{fmt.Sprintf("    %d match%s", n, pick(n == 1, "", "es")), sMuted},
				{pick(b.typing, "    ⏎ done   esc clear", "    / edit   esc clear"), sMuted}}
		} else {
			chips = append(chips, Seg{"/ search", sMuted})
		}
	} else {
		needs := agentsIn("NEEDS YOU")
		chip(needs, pick(needs == 1, "◆ # agent needs you", "◆ # agents need you"), bYellow)
		for _, tw := range toneWords {
			chip(count(tw.tone), toneGlyph[tw.tone]+" # "+tw.words, toneStyle[tw.tone][1])
		}
		chip(count(toneReview), "◉ # to review", bCyan)
		if d != nil && len(chips) == 0 {
			chips = append(chips, Seg{"All clear. Nothing needs you right now.", sGreen})
		}
	}
	if d == nil && b.view != viewSetup {
		chips = append(chips, Seg{"Loading tickets, PRs and agents…", sMuted})
	}

	var stamp []Seg
	switch {
	case b.refreshing || b.othersRefreshing:
		stamp = []Seg{{"◐ refreshing", sBlue}}
	case b.flash != "" && time.Now().Before(b.flashUntil):
		stamp = []Seg{{b.flash, b.flashStyle}}
	case d != nil:
		// Go has no locale formatting, so the time is always in 12-hour form.
		stamp = []Seg{{"updated " + time.UnixMilli(d.At).Format("03:04 PM"), sMuted}}
	}
	title := []Seg{{"Nest", sBold}}
	for i, v := range views {
		title = append(title, Seg{"   ", ""}, Seg{fmt.Sprintf("%d ", i+1), sMuted}, Seg{v.label, pick(v.key == b.view, bCyan, sMuted)})
	}
	lines = append(lines, frameTop(W, round, sMuted, title, stamp))
	lines = append(lines, frameRow(W, round, sMuted, chips))
	epics := b.epics()
	for i, e := range epics[:min(2, len(epics))] {
		lines = append(lines, b.progressRow(e, W, len(lines), &images, i))
	}
	lines = append(lines, frameBottom(W, round, sMuted, nil))
	if d != nil && len(d.Errors) > 0 && b.view != viewSetup {
		lines = append(lines, fit([]Seg{{" ! " + strings.Join(d.Errors, "   "), sRed}}, W))
	} else {
		lines = append(lines, strings.Repeat(" ", W))
	}

	areaTop := len(lines)
	areaH := H - areaTop - detailH
	switch b.view {
	case viewSetup:
		lines = append(lines, b.setup.render(W, areaTop, areaH)...)
	case viewGraph:
		lines = append(lines, b.graphView(W, areaTop, areaH, &images)...)
	case viewAgents:
		lines = append(lines, b.agentsView(W, areaTop, areaH)...)
	default:
		lines = append(lines, b.columnsView(W, areaTop, areaH)...)
	}
	for len(lines) < H-detailH {
		lines = append(lines, strings.Repeat(" ", W))
	}
	return append(lines[:H-detailH], b.detail(W)...), images
}

// columnsView draws the six columns of cards in height rows.
func (b *board) columnsView(W, top, height int) []string {
	const gap = 1
	n := len(columns)
	cw := (W - 2 - gap*(n-1)) / n
	left := strings.Repeat(" ", max(1, (W-(cw*n+gap*(n-1)))/2))
	g, selC, _ := b.position()

	var heads []string
	for i, col := range columns {
		heads = append(heads, fit([]Seg{{"● " + col.title + " ", col.style}, {strconv.Itoa(len(g[i])), sMuted}}, cw))
	}
	lines := []string{left + strings.Join(heads, strings.Repeat(" ", gap))}
	cardsTop := top + 1

	areaH := height - 1
	fits := max(1, areaH/cardH)
	blank := strings.Repeat(" ", cw)
	cols := make([][]string, n)
	for ci, list := range g {
		var rows []string
		if len(list) == 0 {
			rows = append(rows, blank, fit([]Seg{{"  nothing here", sMuted}}, cw))
		} else {
			selI := -1
			if ci == selC {
				selI = max(0, slices.IndexFunc(list, func(it *item) bool { return it.key == b.selKey }))
			}
			scroll := min(b.scroll[ci], max(0, len(list)-fits))
			if selI >= 0 && selI < scroll {
				scroll = selI
			}
			if selI >= scroll+fits {
				scroll = selI - fits + 1
			}
			b.scroll[ci] = scroll
			shown := list[scroll:min(len(list), scroll+fits)]
			x := len(left) + ci*(cw+gap)
			for _, it := range shown {
				y := cardsTop + len(rows)
				b.hits = append(b.hits, hit{it.key, x, x + cw - 1, y, y + cardH - 1})
				rows = append(rows, card(it, it.key == b.selKey, cw)...)
			}
			var more []string
			if scroll > 0 {
				more = append(more, fmt.Sprintf("↑ %d", scroll))
			}
			if below := len(list) - scroll - len(shown); below > 0 {
				more = append(more, fmt.Sprintf("↓ %d more", below))
			}
			if len(more) > 0 && len(rows) < areaH {
				rows = append(rows, fit([]Seg{{"  " + strings.Join(more, "   "), sMuted}}, cw))
			}
		}
		for len(rows) < areaH {
			rows = append(rows, blank)
		}
		cols[ci] = rows[:areaH]
	}
	tail := strings.Repeat(" ", max(0, W-width(left)-cw*n-gap*(n-1)))
	for y := range areaH {
		row := make([]string, n)
		for c := range cols {
			row[c] = cols[c][y]
		}
		lines = append(lines, left+strings.Join(row, strings.Repeat(" ", gap))+tail)
	}
	return lines
}

// card draws one card, cardH rows high.
func card(it *item, isSel bool, cw int) []string {
	tone, toneBold := toneStyle[it.tone][0], toneStyle[it.tone][1]
	bx, border := pick(isSel, heavy, round), pick(isSel, toneBold, sMuted)
	var head, age, title, foot string
	if it.t != nil {
		head, age, title, foot = it.t.Key, shortAgo(it.t.LastActivity()), model.TitleOf(it.t), it.t.Short
	} else {
		r := it.r
		head, age, title = fmt.Sprintf("%s #%d", r.Repo, r.Number), shortAgo(r.CreatedAt), r.Title
		foot = fmt.Sprintf("@%s  +%d −%d", util.Or(r.Author, "?"), r.Additions, r.Deletions)
	}
	return []string{
		frameTop(cw, bx, border, nil, nil),
		frameRaw(bx, border, spread([]Seg{{head, toneBold}}, []Seg{{age, sMuted}}, cw-4)),
		frameRow(cw, bx, border, []Seg{{util.Or(title, "—"), sText}}),
		frameRow(cw, bx, border, []Seg{{foot, tone}}),
		frameBottom(cw, bx, border, nil),
	}
}

// wrapText cuts text into rows that fit in w, at most maxRows of them; the
// first row starts with first and the others are indented to match.
func wrapText(text string, style Style, first string, w, maxRows int) [][]Seg {
	runes := []rune(text)
	w -= width(first)
	var rows [][]Seg
	for i := 0; i < len(runes) && len(rows) < maxRows; i += w {
		lead := pick(len(rows) == 0, first, strings.Repeat(" ", width(first)))
		rows = append(rows, []Seg{{lead, style}, {string(runes[i:min(len(runes), i+w)]), style}})
	}
	return rows
}

// detail draws the panel at the bottom for the selected item.
func (b *board) detail(W int) []string {
	inner := detailH - 2
	hint := func(pairs ...[2]string) []Seg {
		var segs []Seg
		for i, p := range pairs {
			segs = append(segs, Seg{p[0], sBold}, Seg{" " + p[1] + pick(i < len(pairs)-1, "   ", ""), sMuted})
		}
		return segs
	}
	panel := func(border Style, title, right []Seg, body [][]Seg, keys ...[2]string) []string {
		if len(body) > inner {
			body = append(body[:inner-1], []Seg{{fmt.Sprintf("… %d more", len(body)-inner+1), sMuted}})
		}
		out := []string{frameTop(W, round, border, title, right)}
		for k := range inner {
			var row []Seg
			if k < len(body) {
				row = body[k]
			}
			out = append(out, frameRow(W, round, border, row))
		}
		return append(out, frameBottom(W, round, border, hint(keys...)))
	}
	allViews := fmt.Sprintf("1-%d", len(views))
	common := [][2]string{{allViews, "views"}, {"r", "refresh"}, {"esc", "hide"}, {"q", "quit"}}
	with := func(keys ...[2]string) [][2]string { return append(keys, common...) }
	tracker := b.trackerName()

	if b.view == viewSetup {
		title, body, keys := b.setup.panel(W)
		return panel(bCyan, title, nil, body, append(keys, [2]string{allViews, "views"}, [2]string{"esc", "hide"}, [2]string{"q", "quit"})...)
	}
	sel := b.selected()
	switch {
	case sel == nil:
		if b.data == nil {
			return panel(sMuted, []Seg{{"Loading", sBold}}, nil, nil, common...)
		}
		return panel(sMuted, []Seg{{"Nothing on the board", sBold}}, nil, [][]Seg{{},
			{{"Start an agent, open a PR or create a worktree, or run rex-nest --all to see stale tickets.", sMuted}}}, common...)

	case sel.kind == kindNode:
		n := sel.node
		bk := bucketOf(n.Bucket)
		var kids []trackers.Child
		if e := b.currentEpic(); e != nil {
			kids = e.Children
		}
		statusOf := func(k string) string {
			for _, c := range kids {
				if c.Key == k {
					return util.StrOr(c.Status, "?")
				}
			}
			return "?"
		}
		body := [][]Seg{{{"→ ", bk.style}, {util.Str(n.Status), bk.bold}, {"   not on the board: no PR, worktree or agent", sMuted}}, {}}
		for _, k := range n.BlockedBy {
			body = append(body, []Seg{{"⇠ ", sYellow}, {"after " + k + " ", sText}, {"(" + statusOf(k) + ")", sMuted}})
		}
		for _, c := range kids {
			if slices.Contains(c.BlockedBy, n.Key) {
				body = append(body, []Seg{{"⇢ ", sMuted}, {"blocks " + c.Key + " ", sText}, {"(" + util.Str(c.Status) + ")", sMuted}})
			}
		}
		if len(body) == 2 {
			body = append(body, []Seg{{"No blocking links to other tickets in this epic.", sMuted}})
		}
		return panel(bk.bold, []Seg{{n.Key, bk.bold}, {"  ", ""}, {n.Title, sBold}}, []Seg{{util.Str(n.Status), bk.style}}, body,
			with([2]string{"⏎", "open in " + tracker}, [2]string{"e", "next epic"})...)

	case sel.kind == kindTicket:
		t := sel.t
		tone, toneBold := toneStyle[t.Tone][0], toneStyle[t.Tone][1]
		var status []Seg
		if t.Issue != nil && util.Str(t.Issue.Status) != "" {
			style := sMuted
			switch t.Issue.Category {
			case "done":
				style = sGreen
			case "doing":
				style = sBlue
			}
			status = []Seg{{*t.Issue.Status, style}}
		}
		body := [][]Seg{{{"→ ", tone}, {t.Next, toneBold}}}
		if t.Issue != nil {
			for _, bl := range t.Issue.BlockedBy {
				body = append(body, []Seg{{"⇢ ", sYellow}, {"blocked by " + bl.Key + " ", sText}, {"(" + util.Str(bl.Status) + ")", sMuted}})
			}
		}
		body = append(body, nil)
		repoW := 8
		for _, p := range t.PRs {
			repoW = max(repoW, width(p.Repo))
		}
		repoW = min(24, repoW)
		for _, p := range t.PRs {
			body = append(body, prRow(p, repoW))
		}
		for _, w := range t.Worktrees {
			if !t.HasPR(w) {
				body = append(body, worktreeRow(w))
			}
		}
		for _, a := range t.Agents {
			body = append(body, agentRow(a))
		}
		if len(body) == 2 {
			body = append(body, []Seg{{"No PRs, worktrees or agents for this ticket.", sMuted}})
		}
		keys := [][2]string{{"⏎", "actions"}, {"o", "PR"}, {"a", "agent"}, {"w", "worktree"}, {"i", tracker}}
		if b.view == viewGraph {
			keys = append(keys, [2]string{"e", "next epic"})
		}
		return panel(toneBold, []Seg{{t.Key, toneBold}, {"  ", ""}, {model.TitleOf(t), sBold}}, status, body, with(keys...)...)

	case sel.kind == kindReview:
		r := sel.r
		review := Seg{"◌ waiting for review", sMuted}
		switch util.Str(r.Review) {
		case "APPROVED":
			review = Seg{"✓ approved by someone else", sGreen}
		case "CHANGES_REQUESTED":
			review = Seg{"✗ changes requested", sRed}
		}
		ci := ciLabel(util.Str(r.CI)).seg()
		author := "@" + util.Or(r.Author, "?")
		files := "?"
		if r.ChangedFiles != nil {
			files = strconv.Itoa(*r.ChangedFiles)
		}
		body := [][]Seg{
			{{"→ ", sCyan}, {"Review requested by " + author, bCyan}, {"   opened " + shortAgo(r.CreatedAt) + " ago", sMuted}},
			nil,
			{{"⎇ ", sMuted}, {pick(r.Draft, "draft   ", "open   "), pick(r.Draft, sMuted, sText)}, {ci.Text + "   ", ci.Style}, review},
			{{"± ", sMuted}, {fmt.Sprintf("+%d", r.Additions), sGreen}, {" ", ""}, {fmt.Sprintf("−%d", r.Deletions), sRed},
				{fmt.Sprintf("  in %s file%s", files, pick(files == "1", "", "s")), sMuted}},
			{{"↗ ", sMuted}, {r.URL, sMuted}},
		}
		return panel(bCyan, []Seg{{fmt.Sprintf("%s #%d", r.Repo, r.Number), bCyan}, {"  ", ""}, {r.Title, sBold}}, []Seg{{author, sMuted}}, body,
			with([2]string{"⏎", "open PR"})...)
	}

	// The Agents view: an open PR or an agent.
	a := sel.a
	var body [][]Seg
	var title, right []Seg
	var border Style
	var keys [][2]string
	if sel.kind == kindPR {
		p, t := sel.p, sel.t
		tone, toneBold := toneStyle[sel.tone][0], toneStyle[sel.tone][1]
		border = toneBold
		title = []Seg{{t.Key, toneBold}, {"  ", ""}, {util.Or(model.TitleOf(t), p.Title), sBold}}
		if t.Issue != nil && util.Str(t.Issue.Status) != "" {
			right = []Seg{{tracker + ": " + *t.Issue.Status, sMuted}}
		}
		body = append(body, []Seg{{"→ ", tone}, {t.Next, toneBold}}, prRow(p, width(p.Repo)))
		if a != nil {
			others := ""
			if n := len(sel.linked) - 1; n > 0 {
				others = "   +" + util.Plural(n, "other session") + " mention it"
			}
			body = append(body, []Seg{{"◇ ", sMuted}, {"from ", sMuted}, {a.Name, sText}, {fmt.Sprintf("   %s · %s ago", a.Place, shortAgo(a.At)), sMuted}, {others, sMuted}})
		} else {
			body = append(body, []Seg{{"◇ No agent session mentions this PR.", sMuted}})
		}
		keys = [][2]string{{"⏎", pick(a != nil, "go to agent", "open PR")}, {"o", "PR"}, {"i", tracker}}
	} else {
		g := sel.group
		toneKey := sel.tone
		if g != nil && g.tone != "" {
			toneKey = g.tone
		}
		tone, toneBold := toneStyle[toneKey][0], toneStyle[toneKey][1]
		border = toneBold
		title = []Seg{{a.Name, toneBold}}
		right = []Seg{{fmt.Sprintf("%s · %s ago", a.Place, shortAgo(a.At)), sMuted}}
		what := a.State
		if g != nil {
			what = util.UpperFirst(strings.ToLower(g.title))
		}
		body = append(body, []Seg{{"→ ", tone}, {what, toneBold},
			{pick(a.Ticket != "", "   "+a.Ticket, ""), sText}, {pick(a.Cwd != "", "   ⌂ "+config.Tilde(a.Cwd), ""), sMuted}})
		for _, e := range b.prEntries() {
			if mentionsPR(a, e.p) {
				body = append(body, prRow(e.p, width(e.p.Repo)))
			}
		}
		keys = [][2]string{{"⏎", "go to agent"}}
	}
	if a != nil && a.Screen != nil {
		if a.Screen.Prompt != "" {
			body = append(body, wrapText(a.Screen.Prompt, sText, "❯ ", W-4, 1)...)
		}
		if a.Screen.Recap != "" {
			body = append(body, wrapText(a.Screen.Recap, sMuted, "※ ", W-4, max(1, detailH-2-len(body)))...)
		}
	}
	return panel(border, title, right, body, append(append(keys, [2]string{"/", "search"}), common...)...)
}
