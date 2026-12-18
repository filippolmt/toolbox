#!/usr/bin/env bash
# Install an npm CLI that keeps config or state under $HOME, and persist those
# directories across container recreation. Optionally install an agent skill
# the package ships.
#
# Usage:
#   cp examples/startup.d/npm-cli-with-state.sh ~/.toolbox/startup.d/<cli>.sh
#   # then edit the four settings below
#
# The binary lives on the `npm-global` mount, the linked directories on the
# `state` mount (~/.toolbox-state), the skill on the `claude` mount. All three
# are default mounts, so a --profile gets its own copy of each: put the hook in
# ~/.toolbox/profiles/<name>/startup.d/ for every profile that needs the CLI.

set -eu

PKG=some-cli                 # npm package name
CMD=some-cli                 # binary it puts on PATH
# Directories the CLI writes under $HOME, relative to it.
DIRS=(.config/some-cli .local/state/some-cli)
SKILL=                       # e.g. skills/some-cli/SKILL.md inside the package; empty for none

if ! command -v "$CMD" >/dev/null 2>&1; then
    echo "    $CMD: installing..."
    if ! npm install -g --silent "$PKG" >"/tmp/$CMD-install.log" 2>&1; then
        echo "    $CMD: install failed (see /tmp/$CMD-install.log)"
        tail -5 "/tmp/$CMD-install.log" | sed 's/^/      /'
        exit 1
    fi
fi

# Each directory becomes a symlink into the state mount. A real directory
# already there holds data written before the hook ran: leave it alone.
for d in "${DIRS[@]}"; do
    src="$HOME/.toolbox-state/$CMD/$d"
    dst="$HOME/$d"
    mkdir -p "$src" "$(dirname "$dst")"
    if [ -d "$dst" ] && [ ! -L "$dst" ]; then
        echo "    $CMD: $dst is a directory, not linked (move its contents to $src)"
        continue
    fi
    ln -sfn "$src" "$dst"
done

if [ -n "$SKILL" ]; then
    name="$(basename "$(dirname "$SKILL")")"
    mkdir -p "$HOME/.claude/skills/$name"
    cp "$(npm root -g)/$PKG/$SKILL" "$HOME/.claude/skills/$name/"
fi

echo "    $CMD: ready"
