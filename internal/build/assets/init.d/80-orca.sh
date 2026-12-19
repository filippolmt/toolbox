#!/usr/bin/env bash
set -euo pipefail

# Orca Shell — install and start Orca's server (CONTEXT.md, Orca Shell).
#
# Gate: TOOLBOX_ORCA_VERSION, which only the Orca Shell's session plan
# carries; its value is the stablyai/orca release tag. Every other shell exits
# here and runs no Orca code.
#
# The entrypoint runs init.d scripts to completion before the shell, so the
# download and the server run in a detached child (`--foreground`): this
# script returns at once and never fails the container. The child appends
# everything it and the server print to $TOOLBOX_ORCA_LOG, serve.log on the
# state mount, which the host reads the pairing link from. The data directory
# ($ORCA_USER_DATA_PATH) is the Orca Shell's own volume instead: Orca keeps
# Unix sockets there, which a Host Share bind cannot hold.
#
# Layout under $ORCA_USER_DATA_PATH/server: one directory per version,
# extracted beside its final name and renamed into place only after the
# archive matched its line in the release's checksum file, and a `current`
# link switched atomically after that; a fresh install then prunes the
# versions older than it. A failed download falls back to the newest cached
# version with a `warning:` line; any other run that ends before a server
# reports ready (a mismatch, a failed download with nothing cached, a failed
# extract, a server that exits at start-up) ends with a `fatal:` line. No
# restart of a crashed server: tini (PID 1) keeps the container up, and the
# log says why the server stopped.
# However the run ends, its last log line is the stop line the host reads as
# "not serving" (internal/orca, ExitedMarker).

[ -n "${TOOLBOX_ORCA_VERSION:-}" ] || exit 0

# shellcheck source=../bin/agent-topology-lib.sh source-path=SCRIPTDIR
. /usr/local/lib/toolbox/agent-topology-lib.sh

data="${ORCA_USER_DATA_PATH:?ORCA_USER_DATA_PATH unset in an Orca Shell}"
log="${TOOLBOX_ORCA_LOG:?TOOLBOX_ORCA_LOG unset in an Orca Shell}"

if [ "${1:-}" != "--foreground" ]; then
    mkdir -p "$data" "$(dirname "$log")"
    setsid nohup bash "$0" --foreground >/dev/null 2>&1 </dev/null &
    disown 2>/dev/null || true
    echo "  orca: starting server ${TOOLBOX_ORCA_VERSION} (log: $log)"
    exit 0
fi

mkdir -p "$data" "$(dirname "$log")"
exec >>"$log" 2>&1 </dev/null
start_at=$(wc -c <"$log")
echo "toolbox: orca ${TOOLBOX_ORCA_VERSION}: start $(date -u +%Y-%m-%dT%H:%M:%SZ)"
tmp=""
# A start that ends with no readiness record past its start line never
# served: a fail(), an exit set -e takes (tar, mv), or a server that died
# before ready. Its fatal: line is the one the host reads to report the
# reason and stop the Orca Shell (orca.WaitPairing). A server that was ready
# and then stopped leaves it up.
reason=""
on_exit() {
    local status=$?
    [ -z "$tmp" ] || rm -rf "$tmp"
    # A readiness record is a line holding a JSON object whose type is
    # orca_server_ready, as the host requires (internal/orca, readLog); text
    # merely quoting one is not.
    jq -nRe 'any(inputs | fromjson? | objects; .type == "orca_server_ready")' \
        <(tail -c +"$((start_at + 1))" "$log") >/dev/null ||
        echo "toolbox: orca: fatal: ${reason:-the start stopped with status $status before any server was ready; see the lines above}"
    echo "toolbox: orca: server stopped with status $status"
}
trap on_exit EXIT

# The desktop app's folder browser opens at this home, so the workspace the
# Orca Shell serves is linked there, under a name its collation lists before
# every dot directory. A link already there (an earlier start's, or one the
# developer made) is re-pointed: the home is the container's own, never host
# state. Anything else at that path stays, named in a warning: line the host
# relays to the toolbox orca terminal. Never fails the start.
ws="${TOOLBOX_HOST_WORKSPACE:-}"
link="$HOME/_workspace"
if [ -d "$ws" ]; then
    if [ -L "$link" ] || [ ! -e "$link" ]; then
        ln -sfn "$ws" "$link" ||
            echo "toolbox: orca: warning: could not link $link to the workspace $ws"
    else
        echo "toolbox: orca: warning: $link exists and is not a link; left as it is (the workspace is $ws)"
    fi
fi

# fail ends an attempt that starts no server, naming the reason on_exit
# writes as its fatal: line.
fail() {
    reason="$*"
    exit 1
}

version="$TOOLBOX_ORCA_VERSION"
# The tag lands in a URL and a path: the host validated it, this re-checks.
if ! [[ "$version" =~ ^v[0-9]+(\.[0-9]+)*$ ]]; then
    fail "refusing malformed version '$version'"
fi

case "$(uname -m)" in
x86_64 | amd64) arch=x64 ;;
aarch64 | arm64) arch=arm64 ;;
*)
    fail "no server build for architecture $(uname -m)"
    ;;
esac

servers="$data/server"
dest="$servers/$version"
mkdir -p "$servers"

installed=""
if [ ! -x "$dest/bin/orca-ide" ]; then
    archive="orca-server-linux-$arch.tar.gz"
    base="https://github.com/stablyai/orca/releases/download/$version"
    # An install killed before its EXIT trap left its directory behind: one
    # Orca Shell per data volume, so none of them is another install's.
    rm -rf "$servers"/.install-*
    # Beside the destination, so the final rename stays on one filesystem.
    tmp=$(mktemp -d "$servers/.install-$version.XXXXXX")
    echo "toolbox: orca: downloading $base/$archive"
    if curl -fsSL --retry 3 -o "$tmp/$archive" "$base/$archive" &&
        curl -fsSL --retry 3 -o "$tmp/sums" "$base/orca-server-sha256sums.txt"; then
        want=$(awk -v f="$archive" '$2 == f || $2 == "*" f { print $1; exit }' "$tmp/sums")
        if [ -z "$want" ]; then
            fail "checksum file has no line for $archive; not installing"
        fi
        got=$(sha256sum "$tmp/$archive" | awk '{ print $1 }')
        if [ "$got" != "$want" ]; then
            fail "checksum mismatch for $archive (got $got, want $want); not installing"
        fi
        mkdir "$tmp/tree"
        tar -xzf "$tmp/$archive" -C "$tmp/tree" --strip-components=1
        rm -rf "$dest"
        mv "$tmp/tree" "$dest"
        rm -rf "$tmp"
        tmp=""
        installed=1
    else
        # Offline: the newest server already cached runs instead, by version
        # order; the warning line is relayed by the host.
        rm -rf "$tmp"
        tmp=""
        cached=$(cd "$servers" && for v in v*; do
            if [ -x "$v/bin/orca-ide" ]; then echo "$v"; fi
        done | sort -V | tail -n 1)
        if [ -z "$cached" ]; then
            fail "could not download Orca server $version and no server is cached; connect to the network and retry"
        fi
        echo "toolbox: orca: warning: could not download Orca server $version; starting the cached $cached instead, which may not match the desktop app"
        version=$cached
    fi
fi

ln -sfn "$version" "$servers/.current.new"
mv -T "$servers/.current.new" "$servers/current"

# Bounded cache: once current is on a fresh install, the versions older than
# it go (by version order); a downgrade keeps the newer one cached.
if [ -n "$installed" ]; then
    for old in "$servers"/v*; do
        v="${old##*/}"
        if [ "$v" != "$version" ] && [ "$(printf '%s\n' "$v" "$version" | sort -V | head -n 1)" = "$v" ]; then
            rm -rf "$old"
        fi
    done
fi

# Orca Skills (CONTEXT.md, Orca Skill; ADR 0028): the whole bundle the server
# about to run ships, cached fallback included, so the skills match it. The
# universal target writes real copies into the container-local ~/.agents/skills
# (read by Codex and pi) and links nothing into the shared ~/.claude. A failure
# is a warning: line the host relays; the server starts anyway.
#
# Claude reads them from a directory of their own in the container's home,
# under no bind mount, which the claude wrapper passes with --add-dir in an
# Orca pane (bin/claude names it too). Rewritten whole at each start, from the
# bundle's names (`skills list`, the list `--all` installs), so a skill a newer
# bundle drops is gone and the cross-agent root's other skills are not copied.
orca_skills_dir=$(toolbox_orca_skills_dir)
copy_claude_skills() {
    local names name
    rm -rf "$orca_skills_dir" || return 1
    names=$("$servers/current/bin/orca-ide" skills list --json | jq -er '.topics[].name') || return 1
    mkdir -p "$orca_skills_dir/.claude/skills" || return 1
    for name in $names; do
        case "$name" in "" | .* | */*) return 1 ;; esac
        cp -R "$(toolbox_agent_skill_root cross-agent)/$name" "$orca_skills_dir/.claude/skills/" || return 1
    done
}
if ! "$servers/current/bin/orca-ide" skills install --all --agent universal; then
    rm -rf "$orca_skills_dir" || true
    echo "toolbox: orca: warning: could not install the Orca skills of server $version; agents in Orca panes will not have them"
elif ! copy_claude_skills; then
    echo "toolbox: orca: warning: could not copy the Orca skills of server $version to $orca_skills_dir; Claude in Orca panes may lack some"
fi

# Wildcard bind: Docker's port forward reaches the container's external
# interface, not its loopback. The advertised address is the host's loopback,
# where the session plan publishes the port (sessionplan.OrcaPort, which the
# build test holds equal to --port). Not exec'd: on_exit logs its end.
"$servers/current/bin/orca-ide" serve --port 6768 --bind 0.0.0.0 --pairing-address 127.0.0.1 --json
