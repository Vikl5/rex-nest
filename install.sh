#!/bin/sh
# Install or update rex-nest:
#   curl -fsSL https://raw.githubusercontent.com/Vikl5/rex-nest/main/install.sh | sh
#
# It downloads the latest release for your system into Rex's config folder,
# asks before adding the require line to init.lua, links the CLI into
# ~/.local/bin and reloads the Rex config. Run it again to update.
#
# If there is no release for your system, or you ask for it, it builds from
# source instead, which needs git and Go. A plugin folder that is a git
# checkout is updated and built from source when Go is installed; without Go,
# a clean checkout is replaced by the release.
#
# Environment:
#   REX_NEST_VERSION      release tag to install, such as v1.2.0 (default: the latest)
#   REX_NEST_FROM_SOURCE  1 to clone and build instead of downloading
#   REX_NEST_REPO         git URL to clone when building (default: the GitHub repo)
#   REX_NEST_BRANCH       branch or tag to build (default: main)
#   REX_NEST_YES=1        add the require line without asking

set -eu

SLUG="Vikl5/rex-nest"
REPO="${REX_NEST_REPO:-https://github.com/$SLUG.git}"
BRANCH="${REX_NEST_BRANCH:-main}"
VERSION="${REX_NEST_VERSION:-latest}"

say() { printf '%s\n' "$*"; }
ok() { printf '  \033[32m✓\033[0m %s\n' "$*"; }
warn() { printf '  \033[33m!\033[0m %s\n' "$*"; }
die() { printf '  \033[31m✗\033[0m %s\n' "$*" >&2; exit 1; }

# The release archive's name for this machine, such as rex-nest_darwin_arm64.
target() {
  os=$(uname -s | tr '[:upper:]' '[:lower:]')
  case $(uname -m) in
    arm64 | aarch64) arch=arm64 ;;
    x86_64 | amd64) arch=amd64 ;;
    *) return 1 ;;
  esac
  case $os in darwin | linux | freebsd) ;; *) return 1 ;; esac
  printf 'rex-nest_%s_%s\n' "$os" "$arch"
}

sha256() {
  if command -v shasum >/dev/null 2>&1; then shasum -a 256 "$1" | cut -d' ' -f1
  elif command -v sha256sum >/dev/null 2>&1; then sha256sum "$1" | cut -d' ' -f1
  fi
}

# Downloads the release into $1, a new folder. Fails when there's no release
# for this machine.
download() {
  name=$(target) || return 1
  command -v curl >/dev/null 2>&1 || return 1
  if [ "$VERSION" = latest ]; then
    base="https://github.com/$SLUG/releases/latest/download"
  else
    base="https://github.com/$SLUG/releases/download/$VERSION"
  fi
  tmp=$(mktemp -d)
  if ! curl -fsSL -o "$tmp/$name.tar.gz" "$base/$name.tar.gz" 2>/dev/null; then
    rm -rf "$tmp"
    return 1
  fi
  want=
  if curl -fsSL -o "$tmp/checksums.txt" "$base/checksums.txt" 2>/dev/null; then
    want=$(grep " $name.tar.gz\$" "$tmp/checksums.txt" | cut -d' ' -f1)
  fi
  got=$(sha256 "$tmp/$name.tar.gz")
  if [ -z "$want" ] || [ -z "$got" ]; then
    rm -rf "$tmp"
    die "couldn't verify the download's checksum. Set REX_NEST_FROM_SOURCE=1 to build from source instead"
  elif [ "$want" != "$got" ]; then
    rm -rf "$tmp"
    die "the download's checksum doesn't match; try again"
  fi
  mkdir -p "$1"
  tar -xzf "$tmp/$name.tar.gz" -C "$1" --strip-components 1
  rm -rf "$tmp"
}

# Builds the binary in the checkout $1.
build() {
  command -v go >/dev/null 2>&1 || die "Go is needed to build rex-nest from source: https://go.dev/dl"
  (cd "$1" && go build -trimpath -ldflags "-X main.version=$(git describe --tags --always --dirty 2>/dev/null || echo dev)" -o bin/rex-nest ./cmd/rex-nest) ||
    die "the build failed"
}

main() {
  say "Installing rex-nest"

  # Requirements
  [ "$(uname -s)" = Darwin ] || warn "rex-nest is only tested on macOS"
  command -v rex >/dev/null 2>&1 || die "rex is not on your PATH. Install Rex first: https://www.superlogical.com/rex"
  ok "rex"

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
  mkdir -p "$config_dir"

  if [ -L "$dir" ]; then
    # A link to a folder you manage, such as a checkout you work on.
    warn "$dir is a link, so it was left as it is. Build it with: go build -o bin/rex-nest ./cmd/rex-nest"
  elif git -C "$dir" rev-parse --git-dir >/dev/null 2>&1 && command -v go >/dev/null 2>&1; then
    # A checkout, with Go to build it: update it and build.
    if [ -n "$(git -C "$dir" status --porcelain)" ]; then
      warn "$dir has local changes, so it wasn't updated"
    else
      git -C "$dir" fetch --quiet --tags origin
      git -C "$dir" checkout --quiet "$BRANCH"
      if git -C "$dir" symbolic-ref -q HEAD >/dev/null; then git -C "$dir" pull --quiet --ff-only; fi
    fi
    build "$dir"
    ok "built $dir ($(git -C "$dir" rev-parse --short HEAD))"
  else
    if git -C "$dir" rev-parse --git-dir >/dev/null 2>&1; then
      # A checkout from an older install, and no Go to build it.
      [ -z "$(git -C "$dir" status --porcelain)" ] ||
        die "$dir has local changes and Go isn't installed. Install Go (https://go.dev/dl), or move the folder aside, and run this again"
      warn "Go isn't installed, so the checkout in $dir is replaced by the release"
    fi
    new="$dir.new.$$"
    rm -rf "$new"
    if [ "${REX_NEST_FROM_SOURCE:-}" != 1 ] && download "$new"; then
      ok "downloaded $("$new/bin/rex-nest" --version 2>/dev/null || echo rex-nest)"
    else
      rm -rf "$new"
      [ "${REX_NEST_FROM_SOURCE:-}" = 1 ] || warn "no release to download for this system, so building from source"
      command -v git >/dev/null 2>&1 || die "git is needed to build rex-nest from source"
      git clone --quiet --branch "$BRANCH" "$REPO" "$new"
      build "$new"
      ok "built rex-nest from $BRANCH"
    fi
    # Swap the new folder in, so a failed update leaves the old one working.
    if [ -e "$dir" ]; then
      rm -rf "$dir.old"
      mv "$dir" "$dir.old"
    fi
    mv "$new" "$dir"
    rm -rf "$dir.old"
    ok "installed into $dir"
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
        printf '\n-- rex-nest dashboard (cmd+j): https://github.com/%s\n%s\n' "$SLUG" "$line" >>"$init"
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
