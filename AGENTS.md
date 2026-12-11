# AGENTS.md

`CLAUDE.md` is a symlink to this file. The README covers what rex-nest does and how users configure it.

## Layout

- `init.lua`: the Rex plugin. It binds the keys, opens the board as a Rex overlay and runs the actions the board asks for (`rex_nest_*`). It runs the board in a loop: when the settings change the board exits with code 75 (`REX_NEST_RESTART`) and the loop starts it again.
- `agents.lua`: a `rex do` script that lists agent sessions as JSON.
- `bin/rex-nest`: the entry point. It parses flags and hands off to `lib/`.
- `lib/config.js`: flags, the config file, the env file for secrets and the ticket-key rules. `lib/settings.js` writes both files for the setup screen.
- `lib/sources/`: one file per local data source (Rex, git worktrees).
- `lib/hosts/`: git hosts for pull requests. `index.js` picks the configured one and documents the adapter interface and the PR shape; `github.js` uses `gh`.
- `lib/trackers/`: issue trackers. `index.js` picks the configured one and maps statuses to phases (`phaseOf`); each tracker file (`jira.js`) returns issues and epics in the shared shape described below.
- `lib/model.js`: joins the sources into tickets and decides each ticket's tone and next step (`assess`).
- `lib/shared-cache.js`: the board state shared between Rex sessions, plus the refresh lock.
- `lib/ui/`: `board.js` holds the interactive board's state, input and render loop. `agents.js`, `graph.js` and `canvas.js` draw the views and images. `setup.js` is the Setup view, built from the `label`, `about` and `fields` each host and tracker carries. `term.js` and `text.js` format the full-screen and plain-text output.
- `assets/demo.json`: the made-up data behind `--demo`.

A tracker exports a factory that takes its config block and the environment and returns `{ name, setup, url(key), issues(keys), epics(keys), check() }`. `check` tells the setup screen whether the settings work. `setup` is null when it's ready, or a hint about what's missing. `issues` returns a `Map` of key to `{ title, status, category, isEpic, parent, blockedBy: [{ key, status }] }`, where `category` is `todo`, `doing` or `done`. `epics` returns `[{ key, title, status, children: [{ key, title, status, category, blockedBy: [key] }] }]`. Leave out what a tracker can't provide: `parent`, `blockedBy` and the whole `epics` function are optional, and the views hide what depends on them. A child's `blockedBy` is always an array, empty if the tracker has no links. Register a new tracker in `TRACKERS` in `index.js`, and give the factory `label`, `about` and `fields` so the setup screen can offer it. A git host works the same way, registered in `HOSTS` in `lib/hosts/index.js`.

`board()` keeps its state in a closure. The view functions in `agents.js` and `graph.js` get that state through the `view` object built in `board()`; add a field there when a view needs more.

## Rules

- Zero dependencies and no build step. The code is plain ESM that runs on Node 20 and later, using only `node:` built-ins, so users install by cloning.
- Keep it generic. Ticket prefixes, the tracker and the worktree folder come from the user's config. Code, defaults, tests and examples use fictional names like the `SHOP` project in `assets/demo.json`.
- Keep `assets/demo.json` fictional, and regenerate the README screenshots from it when a view changes.

## Checks

CI (`.github/workflows/ci.yml`) runs these on Node 20 and 24. All must pass before a PR merges:

```sh
for f in bin/rex-nest $(find lib -name '*.js'); do node --check "$f"; done
luac -p init.lua agents.lua
sh -n install.sh
node -e 'JSON.parse(require("fs").readFileSync("assets/demo.json", "utf8"))'
node bin/rex-nest --help
```

`--help` loads every module, so a wrong import name fails there. A name used without being imported only fails when that code runs, so exercise the code you touched, as below.

## Verifying changes

Compare output before and after your change:

- Data and model: diff `node bin/rex-nest --json` and the plain `node bin/rex-nest` output, ignoring timestamps.
- Board: run `node bin/rex-nest --board --demo` in a full-size Rex tab (`rex run --focus=false -- zsh -f`, then `rex send`). Step through the views with `1` to `4` and capture each with `rex block capture -b <block> --unwrap --trim`. Demo mode never refreshes, writes the shared cache or notifies Rex, so it is safe to run alongside the user's real board.
- Images: the progress bars and the dependency graph are kitty graphics, which captures leave out. A crash in the drawing code still shows in the capture; for how they look, ask the user to check, or take a screenshot.

Close the test tabs afterwards with `rex block close <block>`.

## Kitty graphics

- Cell size comes from the terminal's `CSI 16t` reply and theme colours from OSC 4, 10 and 11 (`probe` and `onReply` in `board.js`). A Rex session that isn't visible replies with a smaller cell size, so images drawn there look coarse.
- Every image is deleted and placed again when the pane size changes; an image's signature includes its row and column so a moved image is redrawn.
