# Contributing to rex-nest

Bug reports, ideas and pull requests are all welcome. For anything bigger than a small fix, open an issue first so we can agree on the approach before you spend time on it.

## Getting set up

You need Rex and Go (the version in `go.mod` or later). The GitHub CLI (`gh`) and Jira are optional, as in the README.

Clone the repo, build it and point Rex at your checkout:

```sh
go build -o bin/rex-nest ./cmd/rex-nest
ln -sfn "$PWD" ~/.config/rex/rex-nest
```

Then load it from `~/.config/rex/init.lua`, as the README describes. Rebuild after a change to the Go code, and it shows up the next time you open the board; changes to `init.lua` show up after you reload the Rex config. If you installed rex-nest with the script before, move `~/.config/rex/rex-nest` aside first.

The code uses only Go's standard library, and that's on purpose. Keep `install.sh` POSIX `sh`, short enough to read before running it, and safe to run again.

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

- CI checks formatting, runs `go vet` and the tests, and checks the Lua and shell files. It has to pass before a PR can merge. The commands are in `AGENTS.md` if you want to run them first.
- Every PR to `main` needs a review from a maintainer, and PRs are squash-merged, so your commits don't need to be tidy.
- Start the PR title with a [conventional commit](https://www.conventionalcommits.org) type, such as `feat: add a GitLab host` or `fix(setup): keep the cursor on save`. The title becomes the commit on `main`, and the release notes are built from those titles: `feat` and `fix` go in the changelog and make a new release, while `docs`, `refactor`, `test`, `ci` and `chore` don't.
- Describe what changed and how you tested it. For a visible change, a screenshot from demo mode helps a lot.
- Keep personal and company details out of the code, examples and screenshots.

## Reporting a security problem

Report it privately from the repo's Security tab, not in a public issue.

## License

By contributing, you agree that your work is released under the [MIT license](LICENSE).
