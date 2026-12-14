# rex-nest

Your coding agents, pull requests and tickets in one Rex dashboard. Press `cmd+j` to see what each agent is doing and which PR it opened, and `⏎` to jump to its session.

![The Agents view: agents grouped by status, open PRs with their next step, and details for the selected agent](assets/agents.png)

## Install

Needs Rex on macOS. Pull requests need the [GitHub CLI](https://cli.github.com) signed in; ticket status and the dependency graph need Jira Cloud.

```sh
curl -fsSL https://raw.githubusercontent.com/Vikl5/rex-nest/main/install.sh | sh
```

The [script](install.sh) installs the latest release into `~/.config/rex/rex-nest`, asks before it adds `require("rex-nest").setup()` to your `init.lua`, links the CLI into `~/.local/bin` and reloads Rex. Run it again to update.

Then press `cmd+j`. On first run the dashboard shows what it detected (`gh` sign-in, worktrees folder, ticket keys in your branches). Press `⏎` to accept, or `j` to add Jira.

Agents appear once they report their status to Rex. Claude Code does this in a Rex pane; for other agents, see "Other agents" below. To try it with made-up data, run `rex-nest --board --demo`.

<details>
<summary>Other ways to install</summary>

- **By hand:** unpack an archive from the [releases page](https://github.com/Vikl5/rex-nest/releases) into `~/.config/rex/rex-nest`, add `require("rex-nest").setup()` to `~/.config/rex/init.lua` and reload Rex.
- **From source:** run the script with `REX_NEST_FROM_SOURCE=1`, or `go build -o bin/rex-nest ./cmd/rex-nest` in a checkout.
- **CLI only:** `go install github.com/Vikl5/rex-nest/cmd/rex-nest@latest`. The `cmd+j` dashboard also needs the plugin files.

Release archives carry a build attestation: `gh attestation verify <archive> --repo Vikl5/rex-nest`.

</details>

## Views

Switch with `1` to `4`:

1. **Agents**: agents grouped by status, and your open PRs with their next step.
2. **Board**: tickets and PRs as cards, from "needs you" to "up next".
3. **Dependencies**: an epic's tickets as a graph of Jira "blocks" links, with progress per epic.
4. **Setup**: git host, issue tracker, ticket prefixes and worktrees folder, each checked as you enter it.

![The Dependencies view: an epic's tickets as a graph, coloured by Jira status, with the selected ticket's links highlighted](assets/dependencies.png)

`cmd+o` opens a quick picker of your tickets, review requests and agents without opening the dashboard.

## Configuration

Use the Setup view (`4`, or `rex-nest --setup`). Settings go to `~/.config/rex-nest/config.json` and secrets to `~/.config/rex-nest/env` (readable only by you). Open dashboards restart when either changes.

Supported so far: GitHub (via `gh`) and Jira Cloud, which needs your email and an [API token](https://id.atlassian.com/manage-profile/security/api-tokens).

To edit the config by hand:

```json
{
  "git": { "type": "github" },
  "tracker": { "type": "jira", "url": "https://example.atlassian.net" },
  "projects": ["ABC", "OPS"]
}
```

`JIRA_EMAIL` and `JIRA_API_TOKEN` from the environment take precedence over the env file.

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

A ticket's phase (`todo`, `progress`, `review`, `test`, `waiting`, `done`) sets its colour in the graph and the suggestion once its PRs merge. By default, statuses containing "test" map to `test`, "review" to `review`, and "customer" or "waiting" to `waiting`; the rest follow the tracker's own category. Your entries are checked first, e.g. `"statuses": { "qa": "test", "closed": "done" }`.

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
| `env_file` | A shell file to source before starting, if you keep `JIRA_EMAIL` and `JIRA_API_TOKEN` elsewhere. |
| `config`   | Overrides values from `config.json`. |

If `~/.local/bin` doesn't exist, put the CLI on your `PATH` yourself: `ln -s ~/.config/rex/rex-nest/bin/rex-nest /usr/local/bin/rex-nest`.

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
<summary>Other agents</summary>

rex-nest works with any agent that reports its status with Rex's [Program Status Protocol](https://www.superlogical.com/rex/docs/build/program-status) (OSC 7501). An agent that doesn't can be wrapped: have its hooks write the report to its terminal when it starts working, waits on you, finishes or fails. For example:

```sh
printf '\033]7501;state=working:app=my-agent\033\\'
```

`state` is `idle`, `working`, `blocked`, `done` or `error`. `msg` (base64) is shown as the agent's next step. The board then lists the agent, links it to the PRs it mentions and to the ticket in its tab title or branch, and lets you jump to it. The last prompt and recap are only read for agents whose screen rex-nest knows (`agentScreens` in `internal/sources/rex.go`).

</details>

<details>
<summary>How it works</summary>

Agents come from Rex's program status and each agent's screen: any PR it mentions and, for Claude Code, the last prompt and the latest `※ recap` line. Screen text never leaves your machine.

Pull requests come from `gh`: your open PRs, PRs merged in the last 60 days, and review requests. A PR is linked to the first matching session:

1. a session on the PR's branch
2. a session on the PR's ticket
3. a session whose ticket appears in the PR's title, branch or description
4. the session that mentions the PR and the fewest other PRs

Open dashboards share a cache in `~/.cache/rex-nest`; one refreshes and the rest follow, so new sessions open with data straight away.

You get a macOS notification when a ticket or agent needs you, or when someone requests your review.

</details>

Contributions are welcome: see [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[MIT](LICENSE)
