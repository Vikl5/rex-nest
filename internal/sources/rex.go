package sources

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	rexnest "github.com/Vikl5/rex-nest"
	"github.com/Vikl5/rex-nest/internal/config"
	"github.com/Vikl5/rex-nest/internal/util"
)

// Agent is a coding agent running in a Rex terminal.
type Agent struct {
	Name      string  `json:"name"`
	App       string  `json:"app"`
	State     string  `json:"state"`
	Unread    bool    `json:"unread"`
	Message   string  `json:"message"`
	At        int64   `json:"at"`
	Place     string  `json:"place"`
	SessionID string  `json:"sessionId"`
	WindowID  string  `json:"windowId"`
	BlockID   string  `json:"blockId"`
	Cwd       string  `json:"cwd"`
	Branch    string  `json:"branch"`
	Ticket    string  `json:"ticket"`
	Screen    *Screen `json:"screen"`
}

var (
	busyRE   = regexp.MustCompile(`work|busy|run|think`)
	failedRE = regexp.MustCompile(`err|fail`)
)

// NeedsYou reports whether the agent waits for an answer.
func (a *Agent) NeedsYou() bool { return a.State == "needs" }

// Busy reports whether the agent is working.
func (a *Agent) Busy() bool { return busyRE.MatchString(a.State) }

// Failed reports whether the agent stopped on an error.
func (a *Agent) Failed() bool { return failedRE.MatchString(a.State) }

// Screen is what the board reads off an agent's terminal.
type Screen struct {
	Prompt   string   `json:"prompt"`
	Recap    string   `json:"recap"`
	Next     string   `json:"next"`
	Mentions []string `json:"mentions"`
	Numbers  []int    `json:"numbers"`
	Hay      string   `json:"hay"`
}

// rexAgent is one row of agents.lua's output.
type rexAgent struct {
	SessionID    string  `json:"session_id"`
	SessionLabel string  `json:"session_label"`
	WindowID     string  `json:"window_id"`
	BlockID      string  `json:"block_id"`
	App          string  `json:"app"`
	State        string  `json:"state"`
	Msg          *string `json:"msg"`
	UpdatedAt    string  `json:"updated_at"`
	Title        string  `json:"title"`
	Cwd          string  `json:"cwd"`
}

var rexState = map[string]string{"blocked": "needs", "working": "working", "done": "done", "error": "error", "idle": "idle"}

// RexBin is the rex command: REX_BIN_DIR/rex, or rex on the PATH.
func RexBin() string {
	if d := os.Getenv("REX_BIN_DIR"); d != "" {
		return filepath.Join(d, "rex")
	}
	return "rex"
}

// screenMarks match the lines where an agent's terminal shows the user's last
// prompt and the agent's own recap.
type screenMarks struct{ prompt, recap *regexp.Regexp }

// agentScreens holds the screen marks of the agents rex-nest knows, by the app
// name they report to Rex. Other agents get no prompt or recap; the rest of the
// screen is read the same for every agent.
var agentScreens = map[string]screenMarks{
	"claude-code": {regexp.MustCompile(`^❯\s+(\S.*)$`), regexp.MustCompile(`^※ recap:\s*(.*)$`)},
}

var (
	nextRE   = regexp.MustCompile(`(?i)\bNext(?: step)?[:,]\s*(.+)$`)
	numberRE = regexp.MustCompile(`#(\d{2,6})\b`)
	nonBlank = regexp.MustCompile(`\S`)
)

func readScreen(app, raw string, mentions func(string) []string) *Screen {
	all := strings.Split(raw, "\n")
	if len(all) > 800 {
		all = all[len(all)-800:]
	}
	s := &Screen{Mentions: []string{}, Numbers: []int{}}
	if marks, ok := agentScreens[app]; ok {
		for _, l := range all {
			if p := marks.prompt.FindStringSubmatch(l); p != nil {
				s.Prompt = strings.TrimSpace(p[1])
			}
			if r := marks.recap.FindStringSubmatch(l); r != nil {
				s.Recap = strings.TrimSpace(r[1])
			}
		}
	}
	if m := nextRE.FindStringSubmatch(s.Recap); m != nil {
		s.Next = m[1]
	}
	text := strings.Join(all, "\n")
	if mentions != nil {
		for _, k := range mentions(text) {
			if !slices.Contains(s.Mentions, k) {
				s.Mentions = append(s.Mentions, k)
			}
		}
	}
	for _, m := range numberRE.FindAllStringSubmatch(text, -1) {
		if n, _ := strconv.Atoi(m[1]); !slices.Contains(s.Numbers, n) {
			s.Numbers = append(s.Numbers, n)
		}
	}
	var lines []string
	for _, l := range all {
		if nonBlank.MatchString(l) {
			lines = append(lines, l)
		}
	}
	if len(lines) > 300 {
		lines = lines[len(lines)-300:]
	}
	hay := strings.ToLower(strings.Join(lines, " "))
	// Keep the last 30,000 bytes, starting on a whole character.
	if cut := len(hay) - 30000; cut > 0 {
		for cut < len(hay) && !utf8.RuneStart(hay[cut]) {
			cut++
		}
		hay = hay[cut:]
	}
	s.Hay = hay
	return s
}

// AgentOptions are what LoadAgents needs besides the config.
type AgentOptions struct {
	// Mentions finds PR links in screen text; nil when there's no git host.
	Mentions func(text string) []string
	// Reuse maps block IDs to screens read earlier. Those agents keep their
	// screen instead of capturing their scrollback again, unless Changed
	// lists their block.
	Reuse   map[string]*Screen
	Changed map[string]bool
}

// LoadAgents lists the coding agents Rex knows about and reads each one's screen.
func LoadAgents(ctx context.Context, c *config.Config, o AgentOptions) ([]*Agent, error) {
	out, err := util.RunInput(ctx, 8*time.Second, rexnest.AgentsLua, RexBin(), "do", "-")
	if err != nil {
		return nil, err
	}
	var rows []rexAgent
	if strings.TrimSpace(out) != "" && !strings.HasPrefix(strings.TrimSpace(out), "{") {
		if err := json.Unmarshal([]byte(out), &rows); err != nil {
			return nil, err
		}
	}
	return util.Limit(rows, 8, func(a rexAgent) *Agent {
		branch := ""
		if a.Cwd != "" {
			branch, _ = util.Git(ctx, a.Cwd, "rev-parse", "--abbrev-ref", "HEAD")
		}
		ticket := c.TicketOf(a.Title)
		if ticket == "" {
			ticket = c.TicketOf(branch)
		}
		screen, reused := o.Reuse[a.BlockID]
		if !reused || o.Changed[a.BlockID] {
			screen = nil
			if out, err := util.Run(ctx, 5*time.Second, RexBin(), "block", "capture", "-s", a.SessionID, "-b", a.BlockID, "--unwrap", "--trim"); err == nil {
				screen = readScreen(a.App, out, o.Mentions)
			}
		}
		state, ok := rexState[a.State]
		if !ok {
			state = a.State
		}
		var at int64
		if a.UpdatedAt != "" {
			at = util.ParseTime(a.UpdatedAt)
		}
		place := a.SessionLabel
		if place == "" {
			place = "Rex"
		}
		return &Agent{
			Name:      util.Or(a.Title, a.SessionLabel, a.App),
			App:       a.App,
			State:     state,
			Unread:    a.State == "done",
			Message:   util.Str(a.Msg),
			At:        at,
			Place:     place,
			SessionID: a.SessionID,
			WindowID:  a.WindowID,
			BlockID:   a.BlockID,
			Cwd:       a.Cwd,
			Branch:    branch,
			Ticket:    ticket,
			Screen:    screen,
		}
	}), nil
}

// AgentEvent says an agent's terminal changed: Kind is "status" when the agent
// reported a new status, "removed" when its status went away and "closed"
// when the terminal closed.
type AgentEvent struct {
	BlockID string
	Kind    string
}

type rexEvent struct {
	Payload struct {
		Event *struct {
			Type    string `json:"type"`
			Payload struct {
				BlockID string `json:"block_id"`
				Name    string `json:"name"`
				Payload struct {
					Record struct {
						App          string `json:"app"`
						EffectiveApp string `json:"effective_app"`
					} `json:"record"`
				} `json:"payload"`
			} `json:"payload"`
		} `json:"event"`
	} `json:"payload"`
}

// WatchAgents follows `rex events` and sends an event when an agent reports a
// new status or a terminal closes. Reports from rex-nest boards are left out:
// every board reports its own status, and reacting to those would make boards
// in different sessions wake each other up forever. self is this board's own
// block. If rex events stops, it starts again after 5 seconds. It stops when
// ctx ends.
func WatchAgents(ctx context.Context, self string, out chan<- AgentEvent) {
	go func() {
		for ctx.Err() == nil {
			watchOnce(ctx, self, out)
			select {
			case <-ctx.Done():
			case <-time.After(5 * time.Second):
			}
		}
	}()
}

// watchOnce follows one run of rex events until it ends or ctx does.
func watchOnce(ctx context.Context, self string, out chan<- AgentEvent) {
	cmd := exec.CommandContext(ctx, RexBin(), "events", "--all", "--json")
	stdout, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return
	}
	defer cmd.Wait()
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	for sc.Scan() {
		if ev, ok := parseEvent(sc.Bytes(), self); ok {
			select {
			case out <- ev:
			case <-ctx.Done():
				return
			}
		}
	}
}

func parseEvent(line []byte, self string) (AgentEvent, bool) {
	var ev rexEvent
	if json.Unmarshal(line, &ev) != nil || ev.Payload.Event == nil {
		return AgentEvent{}, false
	}
	e := ev.Payload.Event
	b := e.Payload
	switch {
	case e.Type == "block_closed":
		return AgentEvent{b.BlockID, "closed"}, true
	case e.Type != "block_event" || b.BlockID == "" || b.BlockID == self:
		return AgentEvent{}, false
	case b.Name == "program_status_changed":
		app := b.Payload.Record.EffectiveApp
		if app == "" {
			app = b.Payload.Record.App
		}
		if app == "rex-nest" {
			return AgentEvent{}, false
		}
		return AgentEvent{b.BlockID, "status"}, true
	case b.Name == "program_status_removed":
		return AgentEvent{b.BlockID, "removed"}, true
	}
	return AgentEvent{}, false
}
