# Contributing to rex-nest

Bug reports, ideas and pull requests are all welcome. For anything bigger than a small fix, open an issue first so we can agree on the approach before you spend time on it.

## Getting set up

You need Rex and Node 20 or later. The GitHub CLI (`gh`) and Jira are optional, as in the README.

Clone the repo into Rex's config folder and load it from `~/.config/rex/init.lua`, as the README describes. Rex then runs your working copy: changes to the JavaScript show up the next time you open the board, and changes to `init.lua` after you reload the Rex config. If you already use rex-nest, clone it somewhere else and symlink that folder to `~/.config/rex/rex-nest` while you work.

There's nothing to install or build. The code is plain JavaScript with no npm dependencies, and that's on purpose: `install.sh` installs rex-nest by cloning it. Keep the script POSIX `sh`, short enough to read before running it, and safe to run again.

## Trying your change

Run the board with made-up data in a Rex pane:

```sh
bin/rex-nest --board --demo
```

Demo mode doesn't fetch anything, touch your real board's cache or send notifications, so it's safe to run next to your normal setup. Press `1` to `4` to switch between the views. The Setup view shows made-up settings in demo mode and doesn't save them. Without `--demo` you get your own live data.

If you change a view, update the screenshots in `assets/` from demo mode. If a new feature needs data the demo doesn't have, add it to `assets/demo.json`, and keep it fictional.

## Where things are

`AGENTS.md` describes the layout, the project rules and the checks. It's written for coding agents, but it's the most up-to-date map of the code for people too.

## Pull requests

- CI checks the syntax of every file and runs `rex-nest --help` on Node 20 and 24. It has to pass before a PR can merge. The commands are in `AGENTS.md` if you want to run them first.
- Every PR to `main` needs a review from a maintainer, and PRs are squash-merged, so your commits don't need to be tidy.
- Describe what changed and how you tested it. For a visible change, a screenshot from demo mode helps a lot.
- Keep personal and company details out of the code, examples and screenshots.

## Reporting a security problem

Report it privately from the repo's Security tab, not in a public issue.

## License

By contributing, you agree that your work is released under the [MIT license](LICENSE).
