package ui

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Vikl5/rex-nest/internal/config"
	"github.com/Vikl5/rex-nest/internal/model"
	"github.com/Vikl5/rex-nest/internal/sources"
	"github.com/Vikl5/rex-nest/internal/util"
)

// Boards in different Rex sessions share one refresh: the board holding the
// lock fetches and writes board.json, and the others read it.
const lockTTL = 90 * time.Second

func sharedFile(c *config.Config) string { return filepath.Join(c.CacheDir, "board.json") }
func lockFile(c *config.Config) string   { return filepath.Join(c.CacheDir, "refresh.lock") }

func sharedTime(c *config.Config) time.Time {
	info, err := os.Stat(sharedFile(c))
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}

func readShared(c *config.Config) *model.Data {
	b, err := os.ReadFile(sharedFile(c))
	if err != nil {
		return nil
	}
	var d model.Data
	if json.Unmarshal(b, &d) != nil {
		return nil
	}
	return &d
}

func writeShared(c *config.Config, d *model.Data) {
	b, err := json.Marshal(d)
	if err != nil {
		return
	}
	util.WriteAtomic(sharedFile(c), b, 0o644)
}

// lockHolder returns the pid of the board that holds the refresh lock, -1 when
// it is a process this user can't signal, or 0 when nobody holds it.
func lockHolder(c *config.Config) int {
	b, err := os.ReadFile(lockFile(c))
	if err != nil {
		return 0
	}
	parts := strings.Fields(string(b))
	if len(parts) != 2 {
		return 0
	}
	pid, _ := strconv.Atoi(parts[0])
	at, _ := strconv.ParseInt(parts[1], 10, 64)
	if pid <= 0 || time.Since(time.UnixMilli(at)) > lockTTL {
		return 0
	}
	switch err := syscall.Kill(pid, 0); {
	case err == nil:
		return pid
	case errors.Is(err, syscall.EPERM):
		return -1
	}
	return 0
}

// takeLock takes the refresh lock, clearing a stale one, and reports whether it got it.
func takeLock(c *config.Config) bool {
	os.MkdirAll(c.CacheDir, 0o755)
	for range 2 {
		f, err := os.OpenFile(lockFile(c), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err == nil {
			// A lock without a pid in it reads as free, so one that couldn't be
			// written is removed and this board doesn't refresh.
			_, werr := fmt.Fprintf(f, "%d %d", os.Getpid(), time.Now().UnixMilli())
			if cerr := f.Close(); werr != nil || cerr != nil {
				os.Remove(lockFile(c))
				return false
			}
			return true
		}
		if !errors.Is(err, fs.ErrExist) || lockHolder(c) != 0 {
			return false
		}
		os.Remove(lockFile(c))
	}
	return false
}

// dropLock removes the refresh lock if this board holds it.
func dropLock(c *config.Config) {
	if b, err := os.ReadFile(lockFile(c)); err == nil && strings.HasPrefix(string(b), strconv.Itoa(os.Getpid())+" ") {
		os.Remove(lockFile(c))
	}
}

// live tracks agent events between rebuilds.
type live struct {
	lastEvent int64           // when the last event came, in ms
	changed   map[string]bool // blocks whose screen must be read again
	timer     *time.Timer
	running   bool
	again     bool
}

// onAgentEvent notes an agent's change and reads the agents again shortly
// after, so a burst of events costs one read.
func (b *board) onAgentEvent(ev sources.AgentEvent) {
	known := b.data != nil && b.data.Raw != nil &&
		slices.ContainsFunc(b.data.Raw.Agents, func(a *sources.Agent) bool { return a.BlockID == ev.BlockID })
	if ev.Kind != "status" && !known {
		return
	}
	b.live.lastEvent = time.Now().UnixMilli()
	if b.live.changed == nil {
		b.live.changed = map[string]bool{}
	}
	b.live.changed[ev.BlockID] = true
	if b.live.timer != nil {
		b.live.timer.Stop()
	}
	b.live.timer = time.AfterFunc(300*time.Millisecond, func() { b.post(b.liveAgents) })
}

// liveAgents reads the agents again and rebuilds the tickets from the GitHub
// and tracker data the board already has. Only the agents that changed get
// their screen read again.
func (b *board) liveAgents() {
	if b.data == nil || b.data.Raw == nil {
		return
	}
	if b.live.running {
		b.live.again = true
		return
	}
	b.live.running = true
	changed := b.live.changed
	b.live.changed = nil
	base := b.data
	reuse := map[string]*sources.Screen{}
	for _, a := range base.Raw.Agents {
		reuse[a.BlockID] = a.Screen
	}
	go func() {
		agents, err := b.model.LoadAgents(reuse, changed)
		b.post(func() {
			switch {
			case err != nil:
			case b.data != base && b.data.At != base.At:
				b.live.again = true // new data came in meanwhile
			default:
				d := b.model.Rebuild(b.data, agents)
				d.At, d.Settings = b.data.At, b.data.Settings
				prev := b.data
				b.data = d
				b.report(d)
				b.notify(prev)
				b.model.Cache(d)
			}
			b.live.running = false
			if b.live.again {
				b.live.again = false
				b.liveAgents()
			}
		})
	}()
}

var controlRE = regexp.MustCompile(`[\x00-\x1f\x7f-\x9f]`)

func b64(s string) string {
	r := []rune(controlRE.ReplaceAllString(s, " "))
	return base64.StdEncoding.EncodeToString([]byte(string(r[:min(len(r), 180)])))
}

// osc is a Rex status report.
func osc(pairs ...string) string { return "\x1b]7501;" + strings.Join(pairs, ":") + "\x1b\\" }

// statusReports tells Rex the board's state: the top ticket for the board's
// own status, and one record per ticket.
func statusReports(tickets []*model.Ticket) string {
	n := func(tone string) int {
		c := 0
		for _, t := range tickets {
			if t.Tone == tone {
				c++
			}
		}
		return c
	}
	var root []string
	if len(tickets) == 0 {
		root = []string{"state=idle"}
	} else {
		top := tickets[0]
		switch top.Tone {
		case "you":
			root = []string{"state=blocked", "kind=question", "msg=" + b64(fmt.Sprintf("%d need you · %s: %s", n("you"), top.Key, top.Next))}
		case "broken":
			root = []string{"state=error", "msg=" + b64(fmt.Sprintf("%d broken · %s: %s", n("broken"), top.Key, top.Next))}
		case "ready":
			root = []string{"state=done", "msg=" + b64(fmt.Sprintf("%d ready to merge · %s: %s", n("ready"), top.Key, top.Next))}
		case "busy":
			root = []string{"state=working", "msg=" + b64(fmt.Sprintf("%d in progress", n("busy")))}
		default:
			root = []string{"state=idle", "msg=" + b64(fmt.Sprintf("%d tickets, nothing needs you", len(tickets)))}
		}
	}
	seq := osc("state=clear") + osc(append([]string{"app=rex-nest", "title=" + b64("Nest")}, root...)...)
	states := map[string]string{"you": "state=blocked:kind=question", "broken": "state=error", "ready": "state=done", "busy": "state=working"}
	for _, t := range tickets[:min(len(tickets), 40)] {
		st, ok := states[t.Tone]
		if !ok {
			st = "state=idle"
		}
		seq += osc("id="+t.Key, st, "title="+b64(t.Key), "msg="+b64(t.Next))
	}
	return seq
}

// report sends the status reports when they change: each one is an event
// every board hears.
func (b *board) report(d *model.Data) {
	if b.demo {
		return
	}
	if seq := statusReports(d.Tickets); seq != b.lastReport {
		os.Stdout.WriteString(seq)
		b.lastReport = seq
	}
}

var notifyRE = regexp.MustCompile(`[\x00-\x1f\x7f;]`)

// notify sends a desktop notification for what newly needs you since prev.
func (b *board) notify(prev *model.Data) {
	if prev == nil {
		return
	}
	cur := b.data
	b.data = prev
	before := map[string]string{}
	for _, it := range append(b.items(), b.agentList()...) {
		before[it.key] = it.tone
	}
	b.data = cur
	var msgs []string
	for _, it := range append(b.items(), b.agentList()...) {
		was, seen := before[it.key]
		switch {
		case it.kind == "ticket" && slices.Contains([]string{"you", "broken", "ready"}, it.tone) && was != it.tone:
			msgs = append(msgs, it.t.Key+": "+it.t.Next)
		case it.kind == "review" && !seen:
			msgs = append(msgs, fmt.Sprintf("Review requested: %s #%d %s", it.r.Repo, it.r.Number, it.r.Title))
		case it.kind == "agent" && it.tone == "you" && was != "you":
			msgs = append(msgs, "Agent needs you: "+it.a.Name)
		}
	}
	for _, m := range msgs[:min(len(msgs), 3)] {
		os.Stdout.WriteString("\x1b]9;" + notifyRE.ReplaceAllString(m, " ") + "\x07")
	}
}
