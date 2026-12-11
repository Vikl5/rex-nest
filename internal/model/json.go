package model

import (
	"bytes"
	"encoding/json"
	"time"

	"github.com/Vikl5/rex-nest/internal/trackers"
	"github.com/Vikl5/rex-nest/internal/util"
)

// The output format. Field order and tags are what `rex-nest --json` prints.
type jsonOut struct {
	Tickets        []jsonTicket    `json:"tickets"`
	OtherAgents    []jsonAgent     `json:"otherAgents"`
	ReviewRequests []jsonReview    `json:"reviewRequests"`
	Tracker        *string         `json:"tracker"`
	Errors         []string        `json:"errors"`
	Epics          []trackers.Epic `json:"epics"`
	GeneratedAt    int64           `json:"generatedAt"`
}

type jsonTicket struct {
	Key       string         `json:"key"`
	Title     string         `json:"title"`
	Tone      string         `json:"tone"`
	Label     string         `json:"label"`
	Next      string         `json:"next"`
	Short     string         `json:"short"`
	Issue     jsonIssue      `json:"issue"`
	PRs       []jsonPR       `json:"prs"`
	Worktrees []jsonWorktree `json:"worktrees"`
	Agents    []jsonAgent    `json:"agents"`
}

type jsonIssue struct {
	Tracker *string `json:"tracker"`
	URL     *string `json:"url"`
	Status  *string `json:"status"`
}

type jsonPR struct {
	Repo   string  `json:"repo"`
	Number int     `json:"number"`
	URL    string  `json:"url"`
	State  string  `json:"state"`
	Draft  bool    `json:"draft"`
	CI     *string `json:"ci"`
	Review *string `json:"review"`
}

type jsonWorktree struct {
	Repo   string `json:"repo"`
	Branch string `json:"branch"`
	Path   string `json:"path"`
}

// jsonAgent leaves out At and Message for otherAgents.
type jsonAgent struct {
	Name      string  `json:"name"`
	State     string  `json:"state"`
	Place     string  `json:"place"`
	SessionID string  `json:"sessionId"`
	WindowID  string  `json:"windowId"`
	BlockID   string  `json:"blockId"`
	At        *int64  `json:"at,omitempty"`
	Message   *string `json:"message,omitempty"`
}

type jsonReview struct {
	Repo   string `json:"repo"`
	Number int    `json:"number"`
	URL    string `json:"url"`
	Title  string `json:"title"`
}

// TitleOf is the ticket's title: the tracker's if there is one.
func TitleOf(t *Ticket) string {
	if t.Issue != nil && t.Issue.Title != "" {
		return util.UpperFirst(t.Issue.Title)
	}
	return util.UpperFirst(t.Title)
}

// JSON renders data the way `rex-nest --json` prints it.
func (m *Model) JSON(d *Data) ([]byte, error) {
	var name *string
	if tr := m.tracker(); tr != nil {
		n := tr.Name()
		name = &n
	}
	out := jsonOut{
		Tickets:        []jsonTicket{},
		OtherAgents:    []jsonAgent{},
		ReviewRequests: []jsonReview{},
		Tracker:        name,
		Errors:         d.Errors,
		Epics:          d.Epics,
		GeneratedAt:    time.Now().Unix(),
	}
	for _, t := range d.Tickets {
		jt := jsonTicket{
			Key: t.Key, Title: TitleOf(t), Tone: t.Tone, Label: toneLabel[t.Tone], Next: t.Next, Short: t.Short,
			Issue:     jsonIssue{Tracker: name, URL: t.URL},
			PRs:       []jsonPR{},
			Worktrees: []jsonWorktree{},
			Agents:    []jsonAgent{},
		}
		if t.Issue != nil {
			jt.Issue.Status = t.Issue.Status
		}
		for _, p := range t.PRs {
			jt.PRs = append(jt.PRs, jsonPR{p.Repo, p.Number, p.URL, p.State, p.Draft, p.CI, p.Review})
		}
		for _, w := range t.Worktrees {
			jt.Worktrees = append(jt.Worktrees, jsonWorktree{w.Repo, w.Branch, w.Path})
		}
		for _, a := range t.Agents {
			jt.Agents = append(jt.Agents, jsonAgent{a.Name, a.State, a.Place, a.SessionID, a.WindowID, a.BlockID, &a.At, &a.Message})
		}
		out.Tickets = append(out.Tickets, jt)
	}
	for _, a := range d.Loose {
		out.OtherAgents = append(out.OtherAgents, jsonAgent{Name: a.Name, State: a.State, Place: a.Place, SessionID: a.SessionID, WindowID: a.WindowID, BlockID: a.BlockID})
	}
	for _, r := range d.ReviewRequests {
		out.ReviewRequests = append(out.ReviewRequests, jsonReview{r.Repo, r.Number, r.URL, r.Title})
	}

	// Keep <, > and & as they are; Go escapes them by default.
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	err := enc.Encode(out)
	return buf.Bytes(), err
}
