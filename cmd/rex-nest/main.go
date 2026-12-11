// Command rex-nest shows your coding agents, tickets, pull requests and
// worktrees in one place: as a full-screen board, as text or as JSON.
package main

import (
	"fmt"
	"os"
	"runtime/debug"
	"slices"

	"github.com/Vikl5/rex-nest/internal/config"
	"github.com/Vikl5/rex-nest/internal/hosts"
	"github.com/Vikl5/rex-nest/internal/model"
	"github.com/Vikl5/rex-nest/internal/trackers"
	"github.com/Vikl5/rex-nest/internal/ui"
)

// version is set at build time with -ldflags "-X main.version=v1.2.3". A
// build without it, such as go install, reports the module version Go
// recorded instead.
var version = "dev"

func init() {
	if info, ok := debug.ReadBuildInfo(); ok && version == "dev" && info.Main.Version != "" && info.Main.Version != "(devel)" {
		version = info.Main.Version
	}
}

func main() {
	args := os.Args[1:]
	if slices.Contains(args, "--version") {
		fmt.Println("rex-nest", version)
		return
	}
	if slices.Contains(args, "--help") || slices.Contains(args, "-h") {
		dir, _ := config.Dirs()
		fmt.Printf(`rex-nest — one view of your agents, tickets, PRs and worktrees

  rex-nest              active tickets
  rex-nest ABC-123      one ticket
  rex-nest --all, -a    include stale worktrees and old idle agents
  rex-nest --board, -b  full-screen board (in Rex: cmd+j)
  rex-nest --json       machine-readable, used by the Rex plugin
  rex-nest --board --demo  the board with made-up data
  rex-nest --setup      the board's setup screen: git host, issue tracker and more
  rex-nest --version    the version

  config: %s/config.json
    git        git host for pull requests: { "type": "github" } (default) or { "type": "none" }
    projects   ticket key prefixes, e.g. ["ABC", "OPS"]; empty matches any upper-case KEY-123
    tracker    issue tracker, e.g. { "type": "jira", "url": "https://example.atlassian.net" }
    tracker.statuses  status name (or part of one) to phase: todo, progress, review, test, waiting, done
    worktrees  folder laid out as <repo>/<branch>, e.g. "~/worktrees"; unset to skip
    refresh    seconds between refreshes (default 30)
    view       first view: "agents", "board" or "graph" (default "agents")
  env: JIRA_EMAIL, JIRA_API_TOKEN for Jira, read from the environment or %s/env
       REX_NEST_CONFIG (JSON) overrides the config file
`, dir, dir)
		return
	}
	cfg, err := config.Load(args)
	if err != nil {
		fail(err)
	}
	if n := pageSize(); n > 0 {
		hosts.GitHubPage, hosts.GitHubMaxPages = n, 1000
		trackers.JiraPage, trackers.JiraMaxPages = n, 1000
	}

	m := model.New(cfg)
	switch {
	case cfg.JSON:
		data := m.Collect()
		m.Cache(data)
		out, err := m.JSON(data)
		if err != nil {
			fail(err)
		}
		os.Stdout.Write(out)
	case (cfg.Board || cfg.Watch || cfg.Setup) && ui.IsTerminal(0) && ui.IsTerminal(1):
		if err := ui.Run(m, cfg); err != nil {
			fail(err)
		}
	default:
		fmt.Println(ui.Text(m.Collect()))
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "rex-nest:", err)
	os.Exit(1)
}

// pageSize reads REX_NEST_PAGE, a smaller page size for GitHub and Jira
// searches that forces paging, for testing.
func pageSize() int {
	var n int
	fmt.Sscan(os.Getenv("REX_NEST_PAGE"), &n)
	return n
}
