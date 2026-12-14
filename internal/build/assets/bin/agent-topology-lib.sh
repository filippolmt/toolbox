#!/usr/bin/env bash

# Shared facts about the coding agents bundled in the canonical image.
toolbox_agent_names() {
    printf '%s\n' claude codex pi
}

toolbox_agent_home() {
    case "$1" in
        claude) printf '%s\n' "${CLAUDE_CONFIG_DIR:-$HOME/.claude}" ;;
        codex) printf '%s\n' "${CODEX_HOME:-$HOME/.codex}" ;;
        pi) printf '%s\n' "$HOME/.pi" ;;
        *) return 2 ;;
    esac
}

toolbox_agent_skill_root() {
    case "$1" in
        claude) printf '%s/skills\n' "$(toolbox_agent_home claude)" ;;
        codex|pi|cross-agent) printf '%s/.agents/skills\n' "$HOME" ;;
        *) return 2 ;;
    esac
}

# The Orca Skills directory (CONTEXT.md, Orca Skill) Claude reads with
# --add-dir in an Orca pane: init.d/80-orca.sh fills it; bin/claude, a /bin/sh
# wrapper that sources no library, names it too.
toolbox_orca_skills_dir() {
    printf '%s/.orca-skills\n' "$HOME"
}

toolbox_agent_available() {
    command -v "$1" >/dev/null 2>&1
}

toolbox_agent_persistent() {
    local home
    home=$(toolbox_agent_home "$1") || return
    [ -d "$home" ]
}

toolbox_for_each_active_skill_root() {
    local callback="$1"
    if toolbox_agent_available claude && toolbox_agent_persistent claude; then
        "$callback" claude "$(toolbox_agent_skill_root claude)"
    fi
    if toolbox_agent_available codex || toolbox_agent_available pi; then
        "$callback" cross-agent "$(toolbox_agent_skill_root cross-agent)"
    fi
}

# Global skills the image bakes at build, each extracted from the release that
# ships its tool (Dockerfile fetch stages), so a skill never describes another
# version and installing one needs no network.
toolbox_baked_skills=/usr/local/share/toolbox/skills

# toolbox_sync_skill NAME copies the baked skill NAME into every active skill
# root, only where the copy there differs: a current copy is never rewritten, a
# missing one self-heals (~/.agents is container-local and starts empty on every
# recreate) and a hand edit is replaced. Nothing baked, nothing to do. A root
# that fails is reported and the others still run; the return status is 1 when
# any root failed, so a caller under `set -e` that must go on adds `|| true`.
toolbox_sync_skill() {
    [ -s "$toolbox_baked_skills/$1/SKILL.md" ] || return 0
    # Read and set by the callback through bash's dynamic scoping.
    local _toolbox_skill_name="$1" _toolbox_skill_failed=0
    toolbox_for_each_active_skill_root _toolbox_sync_skill_into
    return "$_toolbox_skill_failed"
}

# Replaced whole, so a file upstream dropped does not linger. A Claude skill
# root is one host mount shared by every toolbox container, so the swap runs
# under a lock — kept in the state mount, every container shares it, and not in
# the skill root, which an agent scans. The staging copy must sit in the root
# (a rename does not cross mounts), so one a killed sync left there is swept
# under the same lock, where no other sync can be mid-swap.
_toolbox_sync_skill_into() {
    local root="$2" name="$_toolbox_skill_name"
    local src="$toolbox_baked_skills/$name" lock="$HOME/.toolbox-state/.skill-$name.lock"
    if ! mkdir -p "$root" "${lock%/*}" || ! (
        flock 9
        rm -rf "$root/.$name".?????? "$root/.$name".??????.old
        if [ -d "$root/$name" ] && diff -r "$src" "$root/$name" >/dev/null 2>&1; then
            exit 0
        fi
        # `set -e` does not apply inside an `if !` condition, so every step
        # checks its own status: a half-moved old copy must stop the swap, or
        # `mv` would nest the new tree inside it. Two renames, so a reader on
        # another container never finds the skill half-written and misses it
        # only for that instant.
        tmp=$(mktemp -d "$root/.$name.XXXXXX") || exit 1
        if cp -R "$src/." "$tmp/" && chmod 0755 "$tmp" \
            && { [ ! -e "$root/$name" ] || mv "$root/$name" "$tmp.old"; } \
            && mv "$tmp" "$root/$name"; then
            rm -rf "$tmp.old"
            exit 0
        fi
        rm -rf "$tmp"
        exit 1
    ) 9>"$lock"; then
        echo "toolbox: $name skill install into $root failed (non-fatal)"
        _toolbox_skill_failed=1
    fi
}

# Credential Owner (CONTEXT.md) state: one host per line, written by
# toolbox_own_credential_hosts, read by the bridge credential shim, cleared by
# the entrypoint before the Init Sequence.
toolbox_credential_owners=/etc/toolbox/credential-owners

# toolbox_own_credential_hosts BIN HOST... makes the forge CLI at BIN (gh,
# glab) the Credential Owner of exactly the HOSTs: git's helper for each
# becomes `BIN auth git-credential`, by absolute path so it runs under a
# scrubbed PATH (`brew tap`), and the host is recorded as owned, so the bridge
# shim stands back for it on get, store and erase. A helper line of BIN's for a
# host not listed — logged out since the last start — is removed: unowned, it
# would fan store and erase out to the bridge. Other helpers are never touched.
# System gitconfig only (the host ~/.gitconfig is a RW host mount), under the
# gitconfig lock: Init Sequence scripts run in parallel, and both CLIs write
# the same state file. The lock file is NOT /etc/gitconfig.lock, git's own
# lockfile name. Non-fatal: a host that fails is reported and stays on the
# bridge.
toolbox_own_credential_hosts() {
    sudo flock /tmp/toolbox-gitconfig.lock sh -c '
        cli=${1##*/} helper="!$1 auth git-credential" owners=$2
        shift 2
        git config --system --get-regexp "^credential\..*\.helper\$" 2>/dev/null |
            while read -r key value; do
                host=${key#credential.https://} host=${host%.helper}
                [ "$value" = "$helper" ] || continue
                case " $* " in *" $host "*) continue ;; esac
                git config --system --fixed-value --unset-all "$key" "$helper" ||
                    echo "toolbox: $cli credential helper for $host not removed (non-fatal)"
            done
        # A helper whose record fails is taken back: registered but unowned, the
        # host would fan store and erase out to the bridge.
        for host in "$@"; do
            key="credential.https://$host.helper"
            git config --system "$key" "$helper" || { echo "toolbox: $cli credential helper for $host failed (non-fatal — $host stays on the git credential bridge; SSH remotes via the RO ~/.ssh mount still work)"; continue; }
            grep -qxF -- "$host" "$owners" 2>/dev/null || printf "%s\n" "$host" >>"$owners" || {
                git config --system --fixed-value --unset-all "$key" "$helper"
                echo "toolbox: $cli credential owner record for $host failed (non-fatal — $host stays on the git credential bridge; SSH remotes via the RO ~/.ssh mount still work)"
            }
        done
    ' _ "$1" "$toolbox_credential_owners" "${@:2}" ||
        echo "toolbox: ${1##*/} credential helpers not updated (non-fatal — its hosts stay on the git credential bridge)"
}

toolbox_with_claude_settings_lock() {
    local lock="$HOME/.toolbox-state/.claude-settings.lock"
    mkdir -p "$(dirname "$lock")"
    (
        flock 200
        "$@"
    ) 200>"$lock"
}

# Codex's hooks.json has one init.d writer here (25-codex.sh), but it is one
# host mount shared with containers on earlier images, whose Atuin, Herdr,
# Worktrunk and RTK migration still write it; each read-modify-write takes this
# lock.
toolbox_with_codex_hooks_lock() {
    local lock="$HOME/.toolbox-state/.codex-hooks.lock"
    mkdir -p "$(dirname "$lock")"
    (
        flock 201
        "$@"
    ) 201>"$lock"
}

# Rewrites an agent's JSON file in place: `toolbox_rewrite_json FILE PROGRAM
# [jq args...]` runs the jq PROGRAM over FILE, or over {} when FILE is absent or
# empty. A file jq cannot parse is left alone and the call fails: replacing it
# would throw away whatever the user had in it. Empty output means nothing to
# change, and the file is not touched. Otherwise the result replaces FILE
# atomically, keeping its mode. Callers that share FILE hold its lock.
toolbox_rewrite_json() {
    local file="$1" program="$2" tmp
    shift 2
    mkdir -p "$(dirname "$file")" || return 1
    tmp=$(mktemp "$file.XXXXXX") || return 1
    if [ -s "$file" ]; then
        jq "$@" "$program" "$file" >"$tmp" 2>/dev/null || { rm -f "$tmp"; return 1; }
    else
        printf '{}' | jq "$@" "$program" >"$tmp" || { rm -f "$tmp"; return 1; }
    fi
    if [ ! -s "$tmp" ]; then
        rm -f "$tmp"
        return 0
    fi
    [ -e "$file" ] && chmod --reference="$file" "$tmp" 2>/dev/null
    mv -f "$tmp" "$file" || { rm -f "$tmp"; return 1; }
}

# Registers image-owned hook groups in an agent's hooks file:
# `toolbox_merge_hook_groups FILE ADD MARKER_RE`, ADD a JSON list of
# {event, group}, MARKER_RE matching the command of every hook the image owns
# in this family, earlier images' included. Each new group takes the place of
# the first earlier one for its event, so the file keeps its order from one
# start to the next and a rewrite is idempotent. Every other earlier hook of
# the family is dropped, with any group that held nothing else — including
# events no longer hooked. Other hooks are untouched. Callers hold FILE's lock.
# shellcheck disable=SC2016 # jq program, not shell
_toolbox_merge_hooks_jq='
def ours: ((.command? // "") | test($marker_re));
def mine: any(.hooks[]?; ours);
def strip: if mine then (.hooks |= map(select(ours | not)) | select((.hooks | length) > 0)) else . end;
def place($g):
  (first(range(length) as $k | select(.[$k] | mine) | $k) // null) as $i
  | if $i == null then map(strip) + [$g]
    else (.[:$i] | map(strip)) + [.[$i] | strip] + [$g] + (.[$i + 1:] | map(strip)) end;
($add | map(.event)) as $events
| .hooks = ((.hooks // {}) | with_entries(
    if (.key as $k | $events | index($k)) then . else .value |= map(strip) end))
| reduce $add[] as $e (.; .hooks[$e.event] = ((.hooks[$e.event] // []) | place($e.group)))'
toolbox_merge_hook_groups() {
    toolbox_rewrite_json "$1" "$_toolbox_merge_hooks_jq" --argjson add "$2" --arg marker_re "$3"
}

# The agent guardrails hook, built by the Dockerfile's fetch-guardrails stage.
# The build's output path and pi's extension name the same path
# (TestGuardrailsBinaryPathHasOneValue).
toolbox_guardrails_bin=/usr/local/lib/toolbox/agent-guardrails

# Registers the guardrails as a PreToolUse hook on the shell tool in an agent's
# hooks file, Claude Code's settings.json or Codex's hooks.json: both run it
# with the same protocol and match the tool as Bash. Callers hold FILE's lock.
toolbox_merge_guardrails() {
    toolbox_merge_hook_groups "$1" \
        "$(jq -n --arg cmd "$toolbox_guardrails_bin" \
            '[{event: "PreToolUse", group: {matcher: "^Bash$", hooks: [{type: "command", command: $cmd}]}}]')" \
        "^${toolbox_guardrails_bin//./\\.}( |\$)"
}
