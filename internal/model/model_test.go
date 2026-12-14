package model

import (
	"testing"
	"time"

	"github.com/Vikl5/rex-nest/internal/config"
	"github.com/Vikl5/rex-nest/internal/hosts"
	"github.com/Vikl5/rex-nest/internal/sources"
	"github.com/Vikl5/rex-nest/internal/trackers"
)

func newModel(t *testing.T, json string) *Model {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("REX_NEST_CONFIG", json)
	cfg, err := config.Load(nil)
	if err != nil {
		t.Fatal(err)
	}
	return New(cfg)
}

func str(s string) *string { return &s }
func yes() *bool           { b := true; return &b }
func no() *bool            { b := false; return &b }

func pr(repo string, n int, mods ...func(*hosts.PR)) *hosts.PR {
	p := &hosts.PR{Repo: repo, Number: n, State: "OPEN", Head: "feat/SHOP-1", Mergeable: "MERGEABLE"}
	for _, m := range mods {
		m(p)
	}
	return p
}

func TestAssess(t *testing.T) {
	m := newModel(t, `{"tracker":{"type":"jira","url":"https://example.atlassian.net"}}`)
	approved := func(p *hosts.PR) { p.CI, p.Review = str("SUCCESS"), str("APPROVED") }
	cases := []struct {
		name        string
		t           Ticket
		tone        Tone
		short, next string
	}{
		{"agent needs you", Ticket{Agents: []*sources.Agent{{Name: "Fix cart", State: "needs"}}, PRs: []*hosts.PR{pr("shop", 1, approved)}},
			"you", "◆ agent needs you", `Answer the agent "Fix cart"`},
		{"failing checks", Ticket{PRs: []*hosts.PR{pr("shop", 2, func(p *hosts.PR) { p.CI = str("FAILURE") })}},
			"broken", "✗ checks · shop #2", "Fix failing checks on shop #2"},
		{"review comments", Ticket{PRs: []*hosts.PR{pr("shop", 3, func(p *hosts.PR) { p.OpenThreads = 2 })}},
			"you", "✎ 2 comments · #3", "Reply to 2 open review comments on shop #3"},
		{"ready to merge, then another", Ticket{PRs: []*hosts.PR{pr("api", 4, approved), pr("shop", 5, approved)}},
			"ready", "✓ merge api #4", "Merge api #4 (then shop #5)"},
		{"approved but waiting for a dep", Ticket{PRs: []*hosts.PR{pr("shop", 6, approved, func(p *hosts.PR) {
			p.Deps = []hosts.Dep{{Repo: "api", Number: 9, Merged: no()}}
		})}}, "waiting", "⇢ after api #9", "shop #6 is approved; merge api #9 first"},
		{"merged dep doesn't block", Ticket{PRs: []*hosts.PR{pr("shop", 7, approved, func(p *hosts.PR) {
			p.Deps = []hosts.Dep{{Repo: "api", Number: 9, Merged: yes()}}
		})}}, "ready", "✓ merge shop #7", "Merge shop #7"},
		{"merged, in test", Ticket{PRs: []*hosts.PR{pr("shop", 8, func(p *hosts.PR) { p.State = "MERGED" })},
			Issue: &TicketIssue{Issue: trackers.Issue{Status: str("Test"), BlockedBy: []trackers.Blocker{{Key: "SHOP-2", Status: str("Open")}}}, Phase: "test"}},
			"waiting", "◌ in test · after SHOP-2", "Merged; waiting to be tested (blocked by SHOP-2, Open)"},
		{"unpushed worktree", Ticket{Worktrees: []*sources.Worktree{{Repo: "shop", Branch: "feat/SHOP-1", Host: "github", Dirty: 3}}},
			"idle", "✎ uncommitted · shop", "Push shop/feat/SHOP-1 (uncommitted changes)"},
		{"worktree with no PR", Ticket{Worktrees: []*sources.Worktree{{Repo: "shop", Branch: "feat/SHOP-1", Host: "github", Unpushed: new(int)}}},
			"idle", "○ no PR · shop", "Open a PR for shop/feat/SHOP-1"},
		{"worktree on an untracked host", Ticket{Worktrees: []*sources.Worktree{{Repo: "shop", Branch: "feat/SHOP-1", Host: "gitlab", Dirty: 1}}},
			"idle", "○ gitlab", "GitLab branch; PR status not tracked"},
		{"nothing", Ticket{}, "idle", "—", "Nothing pending"},
	}
	for _, tc := range cases {
		tone, next, short := m.assess(&tc.t)
		if tone != tc.tone || next != tc.next || short != tc.short {
			t.Errorf("%s: got (%q, %q, %q), want (%q, %q, %q)", tc.name, tone, next, short, tc.tone, tc.next, tc.short)
		}
	}
}

func TestAssessWithoutGitHost(t *testing.T) {
	m := newModel(t, `{"git":{"type":"none"}}`)
	tk := Ticket{Worktrees: []*sources.Worktree{{Repo: "shop", Branch: "feat/SHOP-1", Host: "github", Unpushed: new(int)}}}
	if _, next, _ := m.assess(&tk); next != "GitHub branch; PR status not tracked" {
		t.Errorf("next = %q", next)
	}
}

func TestBuild(t *testing.T) {
	m := newModel(t, `{}`)
	now := time.Now().UnixMilli()
	raw := &Raw{
		PRs: []*hosts.PR{
			pr("shop", 1, func(p *hosts.PR) { p.Title = "feat(cart): SHOP-1 Add cart"; p.Ticket = "SHOP-1"; p.UpdatedAt = now }),
			pr("shop", 2, func(p *hosts.PR) {
				p.Title = "OPS-9 old"
				p.Ticket = "OPS-9"
				p.State = "MERGED"
				p.MergedAt = now - 30*config.Day
			}),
		},
		Agents:    []*sources.Agent{{Name: "Loose agent", State: "idle", At: now}},
		Worktrees: []*sources.Worktree{{Repo: "shop", Branch: "feat/SHOP-3-fix-totals", Ticket: "SHOP-3", Host: "github", Touched: now}},
		Errors:    []string{},
	}
	d := m.build(raw)
	if len(d.Tickets) != 2 || d.Hidden != 1 {
		t.Fatalf("tickets = %d, hidden = %d", len(d.Tickets), d.Hidden)
	}
	titles := map[string]string{}
	for _, tk := range d.Tickets {
		titles[tk.Key] = TitleOf(tk)
	}
	if titles["SHOP-1"] != "Add cart" || titles["SHOP-3"] != "Fix totals" {
		t.Errorf("titles = %v", titles)
	}
	if len(d.Loose) != 1 {
		t.Errorf("loose = %d", len(d.Loose))
	}
	if got := d.Prefixes.Sorted(); len(got) != 2 || got[0] != "SHOP" || got[1] != "OPS" {
		t.Errorf("prefixes = %v", got)
	}
}

func TestLoadDemoShiftsTimes(t *testing.T) {
	d, err := LoadDemo([]byte(`{"tickets":[],"loose":[{"name":"a","at":-5}],"reviewRequests":[{"repo":"shop","createdAt":-60,"author":"sam"}],"tracker":{"name":"Jira","setup":null}}`))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UnixMilli()
	if at := d.Loose[0].At; at > now-4*60_000 || at < now-6*60_000 {
		t.Errorf("at = %d, want about 5 minutes ago", at)
	}
	if c := d.ReviewRequests[0].CreatedAt; c > now-59*60_000 || c < now-61*60_000 {
		t.Errorf("createdAt = %d, want about an hour ago", c)
	}
	if d.TrackerName != "Jira" || d.ReviewRequests[0].Author != "sam" {
		t.Errorf("data = %+v", d)
	}
}

func TestCarryMergeable(t *testing.T) {
	url := func(u string) func(*hosts.PR) { return func(p *hosts.PR) { p.URL = u } }
	unknown := func(p *hosts.PR) { p.Mergeable, p.MergeState = "UNKNOWN", "UNKNOWN" }
	conflicting := func(p *hosts.PR) { p.Mergeable, p.MergeState = "CONFLICTING", "DIRTY" }
	prev := []*hosts.PR{pr("shop-api", 7, url("u7"), conflicting), pr("shop-api", 8, url("u8"), unknown)}
	now := []*hosts.PR{pr("shop-api", 7, url("u7"), unknown), pr("shop-api", 8, url("u8"), unknown), pr("shop-web", 9, url("u9"), unknown)}
	carryMergeable(now, prev)
	for i, want := range []string{"CONFLICTING DIRTY", "UNKNOWN UNKNOWN", "UNKNOWN UNKNOWN"} {
		if got := now[i].Mergeable + " " + now[i].MergeState; got != want {
			t.Errorf("%s = %s, want %s", now[i].Ref(), got, want)
		}
	}
}

func TestClonePRs(t *testing.T) {
	prev := []*hosts.PR{pr("shop-api", 7)}
	c := clonePRs(prev)
	c[0].Mergeable = "CONFLICTING"
	if prev[0].Mergeable != "MERGEABLE" {
		t.Error("changing a clone changed the original")
	}
}
