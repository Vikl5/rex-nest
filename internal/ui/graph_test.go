package ui

import (
	"testing"

	"github.com/Vikl5/rex-nest/internal/trackers"
)

func TestLayoutEpic(t *testing.T) {
	// SHOP-1 blocks SHOP-2, which blocks SHOP-3. SHOP-4 has no links.
	epic := &trackers.Epic{Key: "SHOP-100", Children: []trackers.Child{
		{Key: "SHOP-1", Title: "Schema", BlockedBy: []string{}},
		{Key: "SHOP-2", Title: "API", BlockedBy: []string{"SHOP-1"}},
		{Key: "SHOP-3", Title: "UI", BlockedBy: []string{"SHOP-2"}},
		{Key: "SHOP-4", Title: "Docs", BlockedBy: []string{}},
	}}
	l := layoutEpic(epic, 160, 0, 30)
	at := map[string]*node{}
	for _, n := range l.nodes {
		at[n.key] = n
	}
	if len(at) != 4 {
		t.Fatalf("nodes = %d", len(at))
	}
	if !(at["SHOP-1"].x < at["SHOP-2"].x && at["SHOP-2"].x < at["SHOP-3"].x) {
		t.Errorf("each ticket should sit right of its blocker: %d %d %d", at["SHOP-1"].x, at["SHOP-2"].x, at["SHOP-3"].x)
	}
	if l.looseTop < 0 || at["SHOP-4"].y < l.looseTop {
		t.Errorf("the unlinked ticket should go below: y=%d looseTop=%d", at["SHOP-4"].y, l.looseTop)
	}
	if len(l.edges) != 2 {
		t.Errorf("edges = %v", l.edges)
	}
	for _, n := range l.nodes {
		if n.x < 0 || n.y < 0 || n.x+n.w > 160 {
			t.Errorf("%s is outside the area: %+v", n.key, *n)
		}
	}
}
