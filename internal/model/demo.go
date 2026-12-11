package model

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/Vikl5/rex-nest/internal/hosts"
	"github.com/Vikl5/rex-nest/internal/sources"
	"github.com/Vikl5/rex-nest/internal/trackers"
)

// LoadDemo reads the made-up data behind --demo. Times in it (at, createdAt,
// updatedAt and touched) are minutes relative to now when zero or negative.
func LoadDemo(b []byte) (*Data, error) {
	var tree any
	if err := json.Unmarshal(b, &tree); err != nil {
		return nil, err
	}
	now := time.Now().UnixMilli()
	shift(tree, now)
	b, _ = json.Marshal(tree)

	var raw struct {
		Tickets        []*Ticket             `json:"tickets"`
		Loose          []*sources.Agent      `json:"loose"`
		ReviewRequests []hosts.ReviewRequest `json:"reviewRequests"`
		Errors         []string              `json:"errors"`
		Hidden         int                   `json:"hidden"`
		Tracker        *struct {
			Name  string  `json:"name"`
			Setup *string `json:"setup"`
		} `json:"tracker"`
		Epics []trackers.Epic `json:"epics"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, err
	}
	d := &Data{At: now, Tickets: raw.Tickets, Loose: raw.Loose, ReviewRequests: raw.ReviewRequests,
		Errors: raw.Errors, Hidden: raw.Hidden, Epics: raw.Epics}
	if raw.Tracker != nil {
		d.TrackerName = raw.Tracker.Name
		if raw.Tracker.Setup != nil {
			d.TrackerSetup = *raw.Tracker.Setup
		}
	}
	return d, nil
}

var relativeTimes = []string{"at", "createdAt", "updatedAt", "touched"}

func shift(v any, now int64) {
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			shift(e, now)
		}
	case map[string]any:
		for k, e := range x {
			if n, ok := e.(float64); ok && n <= 0 && slices.Contains(relativeTimes, k) {
				x[k] = now + int64(n*60_000)
				continue
			}
			shift(e, now)
		}
	}
}
