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
# are default mounts, so a --profile gets its own copy of each, unless shared
# back with --share. startup.d follows the profile too: put the hook in
# ~/.toolbox/profiles/<name>/startup.d/ for every profile that needs the CLI.

set -eu

PKG=some-cli                 # npm package name
CMD=some-cli                 # binary it puts on PATH
# Directories the CLI writes under $HOME, relative to it.
DIRS=(.config/some-cli .local/state/some-cli)
# Directory holding SKILL.md inside the package, e.g. skills/some-cli; empty
# for none. Installed whole, with its sibling files, as ~/.claude/skills/$CMD.
SKILL=

if ! command -v "$CMD" >/dev/null 2>&1; then
    echo "    $CMD: installing..."
    if ! npm install -g --silent "$PKG" >"/tmp/$CMD-install.log" 2>&1; then
        echo "    $CMD: install failed (see /tmp/$CMD-install.log)"
        tail -5 "/tmp/$CMD-install.log" | sed 's/^/      /'
        exit 1
    fi
fi

# Each directory becomes a symlink into the state mount. Anything else already
# there holds data written before the hook ran: leave it alone.
for d in "${DIRS[@]}"; do
    src="$HOME/.toolbox-state/$CMD/$d"
    dst="$HOME/$d"
    mkdir -p "$src" "$(dirname "$dst")"
    if [ -e "$dst" ] && [ ! -L "$dst" ]; then
        echo "    $CMD: $dst already exists, not linked (move its contents to $src)"
        continue
    fi
    ln -sfn "$src" "$dst"
done

# Copied once, like the install; delete ~/.claude/skills/$CMD to refresh it.
skill_dst="$HOME/.claude/skills/$CMD"
if [ -n "$SKILL" ] && [ ! -d "$skill_dst" ]; then
    skill_src="$(npm root -g)/$PKG/$SKILL"
    if [ -d "$skill_src" ]; then
        mkdir -p "$skill_dst"
        cp -R "$skill_src/." "$skill_dst/"
    else
        echo "    $CMD: skill not found at $skill_src ($CMD not installed through npm?)"
    fi
fi

echo "    $CMD: ready"
