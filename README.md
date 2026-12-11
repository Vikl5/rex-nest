# rex-nest

A dashboard for Rex that shows your coding agents, pull requests and tickets in one place. Press `cmd+j` to see what each agent is doing and which PR it opened, and `⏎` to jump to its session.

![The Agents view: agents grouped by status, open PRs with their next step, and details for the selected agent](assets/agents.png)

## Install

You need Rex on macOS. With the [GitHub CLI](https://cli.github.com) logged in you also get pull requests, and with Jira Cloud you get ticket status and the dependency graph.

```sh
curl -fsSL https://raw.githubusercontent.com/Vikl5/rex-nest/main/install.sh | sh
```

Then press `cmd+j`. The first time, the dashboard shows what it found on its own: whether `gh` is signed in, your worktrees folder and the ticket keys in your branches. Press `⏎` to keep them, or `j` to add Jira. The [script](install.sh) downloads the latest release into `~/.config/rex/rex-nest`, asks before it adds `require("rex-nest").setup()` to your `init.lua`, links the `rex-nest` CLI into `~/.local/bin` and reloads the Rex config. Run it again to update.

To install by hand, unpack a release archive from the [releases page](https://github.com/Vikl5/rex-nest/releases) into `~/.config/rex/rex-nest`, add `require("rex-nest").setup()` to `~/.config/rex/init.lua` and reload the Rex config. To build from source instead, run the script with `REX_NEST_FROM_SOURCE=1`, or build a checkout with Go: `go build -o bin/rex-nest ./cmd/rex-nest`. Each release archive carries a build attestation, which you can check with `gh attestation verify <archive> --repo Vikl5/rex-nest`.

`go install github.com/Vikl5/rex-nest/cmd/rex-nest@latest` installs only the `rex-nest` CLI. The `cmd+j` dashboard also needs the plugin files, which the script or a release archive puts in place.

Agents show up once they report their status to Rex, which Claude Code does when it runs in a Rex pane. To try the dashboard with made-up data first, run `rex-nest --board --demo` in a Rex pane.

## Views

Switch with `1` to `4`:

1. **Agents**: every agent grouped by status, and your open PRs with their next step and the session that worked on them.
2. **Board**: tickets and PRs as cards, from "needs you" to "up next".
3. **Dependencies**: an epic's tickets as a graph of Jira's "blocks" links, with a progress bar per epic.
4. **Setup**: your git host, issue tracker, ticket prefixes and worktrees folder. It checks each one as you fill it in, such as whether `gh` is signed in and whether Jira accepts your token.

![The Dependencies view: an epic's tickets as a graph, coloured by Jira status, with the selected ticket's links highlighted](assets/dependencies.png)

To jump to a ticket without opening the dashboard, press `cmd+o`. It opens a quick picker of your tickets, review requests and agents, with the same actions as the board.

## Configuration

Use the Setup view (`4`, or `rex-nest --setup`). It saves to `~/.config/rex-nest/config.json`, and saves secrets such as the Jira API token to `~/.config/rex-nest/env`, which only you can read. Open dashboards restart with the new settings when either file changes.

GitHub, through the `gh` CLI, is the only git host so far, and Jira Cloud the only issue tracker. Jira needs your email and an [API token](https://id.atlassian.com/manage-profile/security/api-tokens).

You can also edit the files by hand:

```json
{
  "git": { "type": "github" },
  "tracker": { "type": "jira", "url": "https://example.atlassian.net" },
  "projects": ["ABC", "OPS"]
}
```

`JIRA_EMAIL` and `JIRA_API_TOKEN` set in the environment win over the env file, so a secrets manager or `setup { env_file = "~/.secrets" }` keeps working.

<details>
<summary>All options</summary>

### config.json

| Key         | Default  | What it does |
| ----------- | -------- | ------------ |
| `git`       | `github` | Your git host for pull requests: `type` (`github` or `none`). |
| `projects`  | none     | Ticket key prefixes. Without them, rex-nest matches any upper-case key like `ABC-123`. |
| `tracker`   | none     | Your issue tracker: `type` (`jira`) and `url`. Leave it out to run without one. |
| `tracker.statuses` | see below | Maps a status name, or part of one, to a phase. |
| `worktrees` | none     | A folder laid out as `<repo>/<branch>`. Each worktree is linked to its ticket. Leave it out to skip worktrees. |
| `refresh`   | `30`     | Seconds between refreshes. |
| `view`      | `agents` | The first view: `agents`, `board` or `graph`. |

The phase decides a ticket's colour in the graph and what rex-nest suggests once its PRs are merged. The phases are `todo`, `progress`, `review`, `test`, `waiting` and `done`. By default a status containing "test" is `test`, "review" is `review`, and "customer" or "waiting" is `waiting`; anything else follows the tracker's own to-do, in-progress or done category. Your entries are checked first, for example `"statuses": { "qa": "test", "closed": "done" }`.

An older `"jira": { "url": ... }` setting still works.

### setup()

```lua
require("rex-nest").setup {
  keys = { toggle = "cmd+j", pick = "cmd+o" },
  bounds = { 0.02, 0.03, 0.96, 0.94 },
  env_file = "~/.secrets",
  config = { projects = { "ABC" } },
}
```

| Option     | What it does |
| ---------- | ------------ |
| `keys`     | `toggle` opens and hides the dashboard (default `cmd+j`). `pick` opens the ticket picker (default `cmd+o`). Set a key to `false` to leave it unbound. |
| `bounds`   | Position and size of the dashboard as fractions of the window: x, y, width, height. |
| `env_file` | A shell file to source before starting, if you keep `JIRA_EMAIL` and `JIRA_API_TOKEN` somewhere other than rex-nest's env file. |
| `config`   | Overrides values from `config.json`. |

The install script links `rex-nest` into `~/.local/bin` if that folder exists. Otherwise, link it onto your `PATH` yourself: `ln -s ~/.config/rex/rex-nest/bin/rex-nest /usr/local/bin/rex-nest`.

</details>

<details>
<summary>Keys</summary>

| Key           | Action |
| ------------- | ------ |
| `1` to `4`   | Agents, Board, Dependencies, Setup |
| `s`           | Save (Setup) |
| `h j k l`     | Move (arrow keys and the mouse work too) |
| `⏎`           | Go to the agent, or open the ticket's actions |
| `/`           | Search agents by name, ticket, folder or anything on their screen |
| `o`           | Open the PR |
| `i`           | Open the ticket in Jira |
| `a`, `w`      | Go to the ticket's agent, open its worktree (Board) |
| `z`           | Show or hide idle agents (Agents) |
| `e`           | Next epic (Dependencies) |
| `r`           | Refresh now |
| `esc`         | Hide the dashboard |
| `q`           | Quit |

</details>

<details>
<summary>How it works</summary>

Agents come from Rex's program status and from the text on each agent's screen. rex-nest reads the last prompt, the latest `※ recap` line and any PR the agent mentions. The screen text never leaves your machine.

Pull requests come from `gh`: your open PRs, PRs merged in the last 60 days, and PRs waiting for your review.

To link a PR to a session, rex-nest takes the first match from this list:

1. a session on the PR's branch
2. a session on the PR's ticket
3. a session whose ticket appears in the PR's title, branch or description
4. the session that mentions the PR and the fewest other PRs

All open dashboards share one cache in `~/.cache/rex-nest`. Only one refreshes at a time and the rest update when it finishes, so a dashboard in a new session opens with data straight away.

You get a macOS notification when a ticket or agent needs you, or when someone asks for your review.

</details>

rex-nest runs on macOS only, with pull requests from GitHub and tickets from Jira Cloud. Contributions are welcome: see [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[MIT](LICENSE)
