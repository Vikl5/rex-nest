#!/bin/sh
# Install or update rex-nest:
#   curl -fsSL https://raw.githubusercontent.com/Vikl5/rex-nest/main/install.sh | sh
#
# It clones rex-nest into Rex's config folder (or pulls if it's already there),
# asks before adding the require line to init.lua, links the CLI into ~/.local/bin
# and reloads the Rex config. Run it again to update.
#
# Environment:
#   REX_NEST_REPO    git URL to clone (default: the GitHub repo)
#   REX_NEST_BRANCH  branch or tag to check out (default: main)
#   REX_NEST_YES=1   add the require line without asking

set -eu

REPO="${REX_NEST_REPO:-https://github.com/Vikl5/rex-nest.git}"
BRANCH="${REX_NEST_BRANCH:-main}"

say() { printf '%s\n' "$*"; }
ok() { printf '  \033[32m✓\033[0m %s\n' "$*"; }
warn() { printf '  \033[33m!\033[0m %s\n' "$*"; }
die() { printf '  \033[31m✗\033[0m %s\n' "$*" >&2; exit 1; }

# Find node the way the plugin does: PATH first, then the newest nvm version.
find_node() {
  if command -v node >/dev/null 2>&1; then command -v node; return; fi
  for d in "$HOME"/.nvm/versions/node/*/bin /opt/homebrew/bin /usr/local/bin "$HOME/.local/bin"; do
    [ -x "$d/node" ] && last="$d/node"
  done
  [ -n "${last:-}" ] && printf '%s\n' "$last"
}

main() {
  say "Installing rex-nest"

  # Requirements
  [ "$(uname -s)" = Darwin ] || warn "rex-nest is only tested on macOS"
  command -v git >/dev/null 2>&1 || die "git is not installed"
  command -v rex >/dev/null 2>&1 || die "rex is not on your PATH. Install Rex first: https://www.superlogical.com/rex"
  ok "rex"

  node=$(find_node || true)
  [ -n "$node" ] || die "Node 20 or later is required and wasn't found"
  major=$("$node" -p 'process.versions.node.split(".")[0]' 2>/dev/null || echo 0)
  [ "$major" -ge 20 ] || die "Node 20 or later is required, found $("$node" --version) at $node"
  ok "node $("$node" --version)"

  if ! command -v gh >/dev/null 2>&1; then
    warn "gh not found. Install the GitHub CLI to see pull requests"
  elif ! gh auth status >/dev/null 2>&1; then
    warn "gh is not logged in. Run 'gh auth login' to see pull requests"
  else
    ok "gh"
  fi

  # Where Rex reads its config, as described by 'rex config --help'
  if [ -n "${REX_CONFIG:-}" ]; then
    init=$REX_CONFIG
    config_dir=$(dirname "$REX_CONFIG")
  else
    config_dir="${XDG_CONFIG_HOME:-$HOME/.config}/rex"
    init="$config_dir/init.lua"
  fi
  dir="$config_dir/rex-nest"

  # Clone or update
  if [ -e "$dir" ]; then
    git -C "$dir" rev-parse --git-dir >/dev/null 2>&1 || die "$dir exists but is not a git checkout. Move it away and run this again"
    if [ -n "$(git -C "$dir" status --porcelain)" ]; then
      warn "$dir has local changes, so it was left as it is"
    else
      git -C "$dir" fetch --quiet --tags origin
      git -C "$dir" checkout --quiet "$BRANCH"
      if git -C "$dir" symbolic-ref -q HEAD >/dev/null; then git -C "$dir" pull --quiet --ff-only; fi
      ok "updated $dir ($(git -C "$dir" rev-parse --short HEAD))"
    fi
  else
    mkdir -p "$config_dir"
    git clone --quiet --branch "$BRANCH" "$REPO" "$dir"
    ok "cloned into $dir"
  fi

  # The require line
  line='require("rex-nest").setup()'
  if [ -f "$init" ] && grep -Eq 'require[ (]*.rex-nest.' "$init"; then
    ok "$init already loads rex-nest"
  elif [ -f "$init" ] && grep -q '^return' "$init"; then
    warn "$init ends with a return, so add this line above it yourself:"
    say "      $line"
  else
    answer=n
    if [ "${REX_NEST_YES:-}" = 1 ]; then
      answer=y
    elif [ -r /dev/tty ] && { exec 3</dev/tty; } 2>/dev/null; then
      printf '  Add %s to %s? [Y/n] ' "$line" "$init"
      read -r answer <&3 || answer=n
      exec 3<&-
      [ -z "$answer" ] && answer=y
    fi
    case $answer in
      y | Y | yes)
        printf '\n-- rex-nest dashboard (cmd+j): https://github.com/Vikl5/rex-nest\n%s\n' "$line" >>"$init"
        ok "added the require line to $init"
        ;;
      *)
        warn "add this line to $init yourself:"
        say "      $line"
        ;;
    esac
  fi

  # The CLI
  if [ -d "$HOME/.local/bin" ]; then
    if [ -e "$HOME/.local/bin/rex-nest" ] && [ ! -L "$HOME/.local/bin/rex-nest" ]; then
      warn "$HOME/.local/bin/rex-nest exists and isn't a link, so it was left alone"
    else
      ln -sf "$dir/bin/rex-nest" "$HOME/.local/bin/rex-nest"
      ok "linked rex-nest into ~/.local/bin"
    fi
  fi

  if rex config reload >/dev/null 2>&1; then ok "reloaded the Rex config"; fi

  say ""
  say "Done. Press cmd+j in Rex to open the dashboard. The first time, it shows what"
  say "it found (GitHub, worktrees, ticket keys) and asks you to confirm."
  say "To try it with made-up data first, run: $dir/bin/rex-nest --board --demo"
}

# Everything runs from main, so a download cut off halfway does nothing.
main "$@"
