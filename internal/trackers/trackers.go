// Package trackers talks to the issue tracker and maps its statuses to phases.
package trackers

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Vikl5/rex-nest/internal/adapter"
	"github.com/Vikl5/rex-nest/internal/config"
)

// Issue is a ticket as the tracker sees it.
type Issue struct {
	Title     string    `json:"title"`
	Status    *string   `json:"status"`
	Category  string    `json:"category"` // todo, doing or done
	IsEpic    bool      `json:"isEpic"`
	Parent    string    `json:"parent"`
	BlockedBy []Blocker `json:"blockedBy"`
}

type Blocker struct {
	Key    string  `json:"key"`
	Status *string `json:"status"`
}

// Epic and Child are written to the JSON as they are, so the field order and
// tags here are the output format.
type Epic struct {
	Key      string  `json:"key"`
	Title    string  `json:"title"`
	Status   *string `json:"status,omitempty"`
	Children []Child `json:"children"`
	URL      *string `json:"url"`
}

type Child struct {
	Key       string   `json:"key"`
	Title     string   `json:"title"`
	Status    *string  `json:"status,omitempty"`
	Category  string   `json:"category"`
	BlockedBy []string `json:"blockedBy"`
	Phase     string   `json:"phase"`
	Bucket    string   `json:"bucket"`
	URL       *string  `json:"url"`
}

// Tracker is an issue tracker adapter.
type Tracker interface {
	Name() string
	Setup() string // what the user must configure, or ""
	URL(key string) *string
	Issues(keys []string) (map[string]Issue, error)
	Epics(keys []string) ([]Epic, error)
	// Check says, for the Setup view, whether the settings work.
	Check() adapter.Check
}

// Adapter describes a tracker for the Setup view and makes its Tracker.
type Adapter struct {
	Type   string
	Label  string
	About  string
	Fields []adapter.Field
	New    func(s *config.Tracker, env adapter.Env) Tracker
}

// Adapters lists the supported trackers, in the order the Setup view shows them.
var Adapters = []Adapter{Jira}

// Find returns the adapter for a tracker type, or nil.
func Find(typ string) *Adapter {
	for i := range Adapters {
		if Adapters[i].Type == typ {
			return &Adapters[i]
		}
	}
	return nil
}

var (
	phases          = []string{"todo", "progress", "review", "test", "waiting", "done"}
	defaultStatuses = [][2]string{{"test", "test"}, {"review", "review"}, {"customer", "waiting"}, {"waiting", "waiting"}}
)

// Registry is the configured tracker plus its status rules.
type Registry struct {
	Tracker  Tracker // nil when none is configured or the type is unknown
	Err      string
	statuses [][2]string
}

// New makes the configured tracker; s is nil when there is none.
func New(s *config.Tracker, env adapter.Env) *Registry {
	r := &Registry{}
	if s == nil {
		return r
	}
	// { ...user, ...defaults, ...user }: the user's names first, then the
	// defaults they didn't set; the user's phase wins.
	merged := slices.Clone(s.Statuses)
	for _, d := range defaultStatuses {
		if !slices.ContainsFunc(s.Statuses, func(u [2]string) bool { return u[0] == d[0] }) {
			merged = append(merged, d)
		}
	}
	var bad []string
	for _, st := range merged {
		r.statuses = append(r.statuses, [2]string{strings.ToLower(st[0]), st[1]})
		if !slices.Contains(phases, st[1]) {
			bad = append(bad, fmt.Sprintf("%q: %q", strings.ToLower(st[0]), st[1]))
		}
	}
	a := Find(s.Type)
	switch {
	case a == nil:
		types := make([]string, len(Adapters))
		for i, a := range Adapters {
			types[i] = a.Type
		}
		r.Err = fmt.Sprintf("unknown tracker %q; supported: %s", s.Type, strings.Join(types, ", "))
	case len(bad) > 0:
		r.Err = fmt.Sprintf("tracker.statuses: %s; phases are %s", strings.Join(bad, ", "), strings.Join(phases, ", "))
	}
	if a != nil {
		r.Tracker = a.New(s, env)
	}
	return r
}

// PhaseOf maps a tracker status to a phase.
func (r *Registry) PhaseOf(status, category string) string {
	if category == "done" {
		return "done"
	}
	name := strings.ToLower(status)
	for _, st := range r.statuses {
		if strings.Contains(name, st[0]) {
			if slices.Contains(phases, st[1]) {
				return st[1]
			}
			break
		}
	}
	if category == "doing" {
		return "progress"
	}
	return "todo"
}
