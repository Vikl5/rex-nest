# AGENTS.md

`CLAUDE.md` is a symlink to this file. The README covers what rex-nest does and how users configure it.

## Layout

rex-nest is one Go binary, `bin/rex-nest`, built from `cmd/rex-nest`, plus the Lua that Rex loads.

- `init.lua`: the Rex plugin. It binds the keys, opens the board as a Rex overlay and runs the actions the board asks for (`rex_nest_*`). It runs the board in a loop: when the settings change, the board exits with code 75 (`REX_NEST_RESTART`) and the loop starts it again.
- `agents.lua`: a `rex do` script that lists agent sessions as JSON. `embed.go` compiles it into the binary, along with `assets/demo.json`.
- `cmd/rex-nest`: flags, help text and the choice between the board, `--json` and plain text.
- `internal/config`: the config file, the env file for secrets and the ticket-key rules (`TicketOf`). `internal/settings` writes both files for the Setup view.
- `internal/sources`: local data sources (Rex agents and their live events, git worktrees).
- `internal/hosts`: git hosts for pull requests. `hosts.go` holds the `Host` interface and the PR shape; `github.go` uses `gh`.
- `internal/trackers`: issue trackers. `trackers.go` holds the `Tracker` interface and maps statuses to phases; `jira.go` uses Jira's REST API.
- `internal/model`: joins the sources into tickets and decides each ticket's tone and next step (`assess`). `json.go` fixes the `--json` field order.
- `internal/adapter`: what host and tracker adapters share: the `Meta` the Setup view shows, the `Check` result and the generic `Find`. `internal/jsonobj` decodes JSON objects in key order. `internal/util` holds helpers that know nothing of the domain.
- `internal/ui`: `board.go` holds the interactive board's state, input and render loop. `agents.go`, `graph.go` and `canvas.go` draw the views and images. `setup.go` is the Setup view. `live.go` covers the board state shared between Rex sessions, the refresh lock and the OSC reports to Rex. `term.go` and `text.go` format the full-screen and plain-text output.
- `assets/demo.json`: the made-up data behind `--demo`.

To add a git host or tracker, implement the interface in `hosts.go` or `trackers.go` and add it to `Adapters` there. Its `Adapter` embeds an `adapter.Meta` with the `Label`, `About` and `Fields` the Setup view shows. A tracker may leave `Parent`, `BlockedBy` and `Epics` empty; the views hide what depends on them.

Commands and requests take a `context.Context`. The board's context ends when it quits or restarts, which stops a refresh still running and the `rex events` watcher. The board runs on one goroutine. Background work hands its result back through `b.post(func())`, which runs the function on the board's goroutine, so the board's state needs no locks. Touch `board` fields only from the loop or from a posted function.

## Rules

- Standard library only, so the repo has no `go.sum` and builds anywhere Go does. Ask the user before adding a module.
- Keep it generic. Ticket prefixes, the tracker and the worktree folder come from the user's config. Code, defaults, tests and examples use fictional names like the `SHOP` project in `assets/demo.json`.
- Keep `assets/demo.json` fictional, and regenerate the README screenshots from `bin/rex-nest --board --demo` when a view changes.
- `init.lua` and other tools read `--json`. Keep its field order and its `null`s stable; the struct tags and `json.go` decide both.
- Keep `install.sh` POSIX `sh` and safe to run again.
- Only people are credited. Commit messages and PR descriptions end with the description of the change, with no `Co-Authored-By` trailer for an AI tool and no "Generated with" line. CI rejects a PR whose commits carry a Claude or Anthropic co-author.
- PR titles are conventional commits (`feat: …`, `fix(setup): …`, `feat!: …` for a breaking change), because the squash commit takes the title and release-please reads it. CI checks the format. Use `feat` and `fix` only for changes a user notices, since those make a release.

## Checks

CI (`.github/workflows/ci.yml`) runs these. All must pass before a PR merges:

```sh
test -z "$(gofmt -l .)"
go vet ./...
go build -o bin/rex-nest ./cmd/rex-nest
go test ./...
bin/rex-nest --help
luac -p init.lua agents.lua
sh -n install.sh && shellcheck install.sh
jq empty assets/demo.json
```

Releases come from release-please (`.github/workflows/release.yml`, `release-please-config.json`). After each merge to `main` it updates a release PR with the next version and `CHANGELOG.md`. Merging that PR tags the release, and the same workflow attaches the archives `install.sh` downloads. Leave `CHANGELOG.md` and `.release-please-manifest.json` to release-please.

## Verifying changes

Compare output before and after your change, with `bin/rex-nest` built from each:

- Data and model: diff `bin/rex-nest --json` and the plain `bin/rex-nest` output, ignoring timestamps.
- Board: run `bin/rex-nest --board --demo` in a full-size Rex tab (`rex run --focus=false -- zsh -f`, then `rex send`). Step through the views with `1` to `4` and capture each with `rex block capture -b <block> --unwrap --trim`. Demo mode never refreshes, writes the shared cache or notifies Rex, so it is safe to run alongside the user's real board.
- Settings and live boards: point `XDG_CONFIG_HOME` and `XDG_CACHE_HOME` at a scratch folder first, so the user's real config, secrets and cache stay as they are.
- Images: the progress bars and the dependency graph are kitty graphics, which captures leave out. A crash in the drawing code still shows in the capture. To see how they look, ask the user to check or take a screenshot.

Close the test tabs afterwards with `rex block close <block>`.

## Kitty graphics

- Cell size comes from the terminal's `CSI 16t` reply and theme colours from OSC 4, 10 and 11 (`probe` and `onReply` in `board.go`). A Rex session that isn't visible replies with a smaller cell size, so images drawn there look coarse.
- Every image is deleted and placed again when the pane size changes. An image's signature includes its row and column, so a moved image is redrawn.
