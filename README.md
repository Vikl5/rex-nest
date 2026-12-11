# rex-nest

A dashboard for Rex that shows your coding agents, pull requests and tickets in one place.

With several agents spread over many Rex sessions, it's easy to lose track of which session opened which PR and what each one is waiting for. Press `cmd+j` to see it all, and `⏎` to jump to an agent.

## What it shows

### Agents (the default view)

- Every agent running in a Rex pane, grouped by status: needs you, error, working, finished and idle.
- Your open PRs, each with its ticket, review and check status, what's left to do, and the session that worked on it.
- Each agent's last prompt and latest recap, so you can tell sessions apart without opening them.

![The Agents view: agents grouped by status, open PRs with their next step, and details for the selected agent](assets/agents.png)

### Board

Tickets and PRs as cards in columns: needs you, to review, ready to merge, in progress, waiting and up next.

### Dependencies

A graph of an epic's tickets, drawn from Jira's "blocks" links. Tickets on the left wait on nothing, and each column to the right waits on something to its left.

![The Dependencies view: an epic's tickets as a graph, coloured by Jira status, with the selected ticket's links highlighted](assets/dependencies.png)

The header shows a progress bar for each epic you're working in. The bar and the graph are images, drawn with the kitty graphics protocol that Rex supports.

## Requirements

- Rex
- Node.js 20 or later
- Optional: the [GitHub CLI](https://cli.github.com) (`gh`), logged in, for pull requests and review requests
- Optional: Jira Cloud, for ticket status, epics and the dependency graph

An agent shows up when it reports its status to Rex. Claude Code does this when it runs in a Rex pane.

## Install

Clone the repo into your Rex config folder:

```sh
git clone https://github.com/Vikl5/rex-nest ~/.config/rex/rex-nest
```

Add this to `~/.config/rex/init.lua`:

```lua
require("rex-nest").setup()
```

Reload the Rex config and press `cmd+j`.

To try it with made-up data first, run `bin/rex-nest --board --demo` in a Rex pane. The screenshots above use this demo data.

To run `rex-nest` in a terminal, link it onto your `PATH`:

```sh
ln -s ~/.config/rex/rex-nest/bin/rex-nest ~/.local/bin/rex-nest
```

## Setup options

You can leave out any of these:

```lua
require("rex-nest").setup {
  keys = { toggle = "cmd+j", pick = "cmd+o" },
  bounds = { 0.02, 0.03, 0.96, 0.94 },
  env_file = "~/.secrets",
  node = "/opt/homebrew/bin/node",
  config = { projects = { "ABC" } },
}
```

| Option     | What it does |
| ---------- | ------------ |
| `keys`     | `toggle` opens and hides the dashboard. `pick` opens a quick ticket picker. Set a key to `false` to leave it unbound. |
| `bounds`   | Position and size of the dashboard as fractions of the window: x, y, width, height. |
| `env_file` | A shell file to source before starting, for `JIRA_EMAIL` and `JIRA_API_TOKEN`. |
| `node`     | Path to `node`, if rex-nest can't find it. By default it looks in nvm, Homebrew and `~/.local/bin`. |
| `config`   | Overrides values from the config file below. |

## Configuration

Data settings go in `~/.config/rex-nest/config.json`. The dashboard and the `rex-nest` command both read it.

```json
{
  "projects": ["ABC", "OPS"],
  "jira": { "url": "https://example.atlassian.net" },
  "worktrees": "~/worktrees",
  "refresh": 30,
  "view": "agents"
}
```

| Key         | Default  | What it does |
| ----------- | -------- | ------------ |
| `projects`  | none     | Ticket key prefixes. Without them, rex-nest matches any upper-case key like `ABC-123`. |
| `jira.url`  | none     | Your Jira site. Leave it out to turn Jira off. |
| `worktrees` | none     | A folder laid out as `<repo>/<branch>`. Each worktree is linked to its ticket. Leave it out to skip worktrees. |
| `refresh`   | `30`     | Seconds between refreshes. |
| `view`      | `agents` | The first view: `agents`, `board` or `graph`. |

Jira also needs `JIRA_EMAIL` and `JIRA_API_TOKEN` in the environment. Create a token at [id.atlassian.com](https://id.atlassian.com/manage-profile/security/api-tokens), and keep it out of the config file.

You don't need any configuration to start. Agents always show; without `gh` there are no pull requests, and without Jira there are no ticket statuses or dependency graph.

## Keys

| Key           | Action |
| ------------- | ------ |
| `1` `2` `3`   | Agents, Board, Dependencies |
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

## How it works

Agents come from Rex's program status and from the text on each agent's screen. rex-nest reads the last prompt, the latest `※ recap` line and any PR the agent mentions. The screen text never leaves your machine.

Pull requests come from `gh`: your open PRs, PRs merged in the last 60 days, and PRs waiting for your review.

To link a PR to a session, rex-nest takes the first match from this list:

1. a session on the PR's branch
2. a session on the PR's ticket
3. a session whose ticket appears in the PR's title, branch or description
4. the session that mentions the PR and the fewest other PRs

All open dashboards share one cache in `~/.cache/rex-nest`. Only one refreshes at a time and the rest update when it finishes, so a dashboard in a new session opens with data straight away.

You get a macOS notification when a ticket or agent needs you, or when someone asks for your review.

## Limitations

- Pull requests come from GitHub only, and tickets from Jira Cloud only.
- It runs on macOS only, because links open with `open`.

## License

[MIT](LICENSE)
