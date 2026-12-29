#!/usr/bin/env bash
# All code sits in main, called on the last line with an exit beside it: bash
# parses a function whole before running it and the exit stops it reading on,
# so editing this file during a long run cannot shift the offsets under the
# running shell (TestSmokeTestIsParsedBeforeItRuns).
main() {
set -e

IMAGE="${1:-ghcr.io/filippolmt/toolbox:latest}"

# pipefail: the check block is piped into `tee` so the sentinel assertion below
# can read it back, and without this the pipeline would report tee's status and
# swallow a failing block.
set -o pipefail
SMOKE_LOG="$(mktemp)"
# One EXIT handler for the whole script: `trap` replaces rather than appends, so
# a second `trap … EXIT` anywhere below would silently drop this cleanup. The
# sections that start their own containers set CLEANUP_CID instead of trapping.
CLEANUP_CID=""
PW_CACHE_VOLUME=""
cleanup() {
    rm -f "${SMOKE_LOG}"
    [ -z "${CLEANUP_CID}" ] || docker rm -f "${CLEANUP_CID}" >/dev/null 2>&1 || true
    [ -z "${PW_CACHE_VOLUME}" ] || docker volume rm -f "${PW_CACHE_VOLUME}" >/dev/null 2>&1 \
        || echo "WARNING: could not remove the Playwright cache volume ${PW_CACHE_VOLUME}" >&2
}
trap cleanup EXIT

# One Playwright browser cache for the whole run, mounted in every container
# that runs init.d, on the directory 40-playwright-cli.sh resolves; root opens
# it to every UID. Why: docs/internals/shell-start.md#playwright-browser-cache-sync
PW_CACHE_VOLUME=$(docker volume create --label toolbox-smoke=playwright-cache)
# Where the setup run and the sentinel probe see the volume, outside the image.
PW_CACHE_PROBE=/cache
PW_CACHE_DIR=$(docker run --rm --user 0 --entrypoint sh -v "${PW_CACHE_VOLUME}:${PW_CACHE_PROBE}" "${IMAGE}" \
    -c 'chmod 0777 "$1" && printf %s "${PLAYWRIGHT_BROWSERS_PATH:-$HOME/.cache/ms-playwright}"' sh "${PW_CACHE_PROBE}")
PW_CACHE_MOUNT="${PW_CACHE_VOLUME}:${PW_CACHE_DIR}"

echo "=== Toolbox Smoke Test ==="
echo "Image: ${IMAGE}"
echo ""

docker run --rm -v "${PW_CACHE_MOUNT}" "${IMAGE}" bash -c '
set -e

PASS=0
FAIL=0
SKIP=0

# Required tools — fail if absent. These are baked unconditionally (base apt
# layer + node from the base image).
check_required() {
    local name="$1"
    shift
    if output=$("$@" 2>&1); then
        echo "OK: ${name} — ${output}"
        PASS=$((PASS+1))
    else
        echo "FAILED: ${name}"
        FAIL=$((FAIL+1))
    fi
}

# Tools that may not yet be installed on a partial build — skip gracefully
# when absent. All CLIs are installed unconditionally in the canonical image,
# so this branch should not fire in production builds.
check_optional() {
    local name="$1"
    local bin="$2"
    shift 2
    if ! command -v "${bin}" >/dev/null 2>&1; then
        echo "SKIP: ${name} (not installed)"
        SKIP=$((SKIP+1))
        return
    fi
    if output=$("$@" 2>&1); then
        echo "OK: ${name} — ${output}"
        PASS=$((PASS+1))
    else
        echo "FAILED: ${name}"
        FAIL=$((FAIL+1))
    fi
}

check_absent() {
    local name="$1"
    if command -v "$name" >/dev/null 2>&1; then
        echo "FAILED: retired ${name} is still installed"
        FAIL=$((FAIL+1))
    else
        echo "OK: retired ${name} absent"
        PASS=$((PASS+1))
    fi
}

# Bundled zsh stack (ZSH-01..08).
#
# Each sub-check is a named function (`_zsh_<name>_check`); the `_zsh_assert`
# reporter invokes it and feeds PASS/FAIL into the outer counters. This
# replaces an earlier nested `sh -c` design that was fragile under quote
# escaping (especially for $HISTFILE / $plugins probes).
check_zsh() {
    if ! command -v zsh >/dev/null 2>&1; then
        echo "SKIP: zsh bundle (not installed)"
        SKIP=$((SKIP+1))
        return
    fi

    _zsh_assert() {
        local name="$1"
        local fn="$2"
        if output=$("$fn" 2>&1); then
            echo "OK: zsh/${name} — ${output}"
            PASS=$((PASS+1))
        else
            echo "FAILED: zsh/${name} — ${output}"
            FAIL=$((FAIL+1))
        fi
    }

    # a. zsh binary is executable at /usr/bin/zsh or /bin/zsh
    _zsh_binary_check() {
        test -x /usr/bin/zsh || test -x /bin/zsh
    }

    # b. oh-my-zsh.sh entrypoint is a file
    _zsh_omz_sh_check() {
        test -f /home/toolbox/.oh-my-zsh/oh-my-zsh.sh
    }

    # c-helper for each of the 4 custom plugins (see loop below)
    _zsh_plugin_check() {
        test -f "/home/toolbox/.oh-my-zsh/custom/plugins/$1/$1.plugin.zsh"
    }

    # c2. the clone is world-writable. fetch-omz sets this itself, because its
    # COPY lands BELOW the user-setup layer, where "chmod -R a+rwX
    # /home/toolbox" runs (ADR 0002) — that chmod can no longer reach it.
    # A regression here is
    # invisible on a green build and only breaks for a host UID other than 1000,
    # which is why it is asserted instead of assumed. Sampling the tree root,
    # the deepest shipped dir and a file is enough: the fetch stage applies one
    # recursive chmod, so a failure is never partial.
    _zsh_omz_perms_check() {
        for p in /home/toolbox/.oh-my-zsh \
                 /home/toolbox/.oh-my-zsh/custom/plugins/fzf-tab \
                 /home/toolbox/.oh-my-zsh/oh-my-zsh.sh; do
            perms=$(stat -c '%A' "$p") || return 1
            case "$perms" in *w*w*w*) ;; *) echo "    not world-writable: $p ($perms)"; return 1 ;; esac
        done
    }

    # d. .git retained, HEAD is a 40-char SHA (R-05 / SPEC ZSH-02)
    _zsh_omz_git_check() {
        head=$(git -c safe.directory=/home/toolbox/.oh-my-zsh -C /home/toolbox/.oh-my-zsh rev-parse HEAD 2>&1) || return 1
        printf "%s" "$head" | grep -Eq "^[a-f0-9]{40}$"
    }

    # e. fzf + zoxide in PATH
    _zsh_fzf_check()    { command -v fzf    >/dev/null; }
    _zsh_zoxide_check() { command -v zoxide >/dev/null; }

    # f. system-wide /etc/zsh/zshrc has the compfix env var
    _zsh_zshrc_compfix_check() {
        test -f /etc/zsh/zshrc && grep -q ZSH_DISABLE_COMPFIX /etc/zsh/zshrc
    }

    # g. interactive shell starts clean — no [oh-my-zsh] warnings on stderr
    _zsh_interactive_clean_check() {
        zsh -i -c : 2>/tmp/zsh_stderr || return 1
        ! grep -q "\[oh-my-zsh\]" /tmp/zsh_stderr
    }

    # h. HISTFILE resolves to the expected path (zsh-interactive probe)
    _zsh_histfile_check() {
        result=$(zsh -i -c "echo \$HISTFILE" 2>/dev/null)
        [ "$result" = "/home/toolbox/.toolbox-state/zsh_history" ]
    }

    # i. `plugins` array has exactly 18 entries after zshrc is sourced
    # (19 in the original plan; fzf + direnv removed — see zshrc.sh rationale.
    # Then `aliases` dropped — we override every OMZ alias below the OMZ source
    # line so the helper plugin paid load cost for nothing. `extract` and
    # `dirhistory` added for `x <file>` extraction + Alt-←/→ dir history,
    # net delta +1).
    _zsh_plugin_count_check() {
        count=$(zsh -i -c "echo \$plugins | wc -w" 2>/dev/null)
        [ "$count" -eq 18 ]
    }

    # j. R-01 / Pitfall 3 — our tf=tofu override wins over OMZ terraform plugin
    _zsh_alias_tf_check() {
        zsh -i -c "alias tf" 2>/dev/null | grep -q "tf=tofu"
    }

    # k. zoxide registered its `z` function
    _zsh_z_function_check() {
        zsh -i -c "type z" 2>/dev/null | grep -q function
    }

    # k2. atuin stays local-only and owns Ctrl-R after fzf is loaded.
    _zsh_atuin_local_check() {
        [ "$(atuin config get auto_sync 2>/dev/null)" = "false" ] || return 1
        zsh -i -c "bindkey \"^R\"" 2>/dev/null | grep -q "atuin-search"
    }

    # l. vendor-completions populated. Three sources feed the directory: the
    # final-stage precompute layer (<tool> completion zsh > _<tool>), fetch
    # stages that extract a prebuilt _<tool> from a release tarball or repo,
    # and apt packages that ship their own. Both Dockerfile sources run under
    # `set -eux`, so a broken generator fails the build — this floor only
    # catches net drops. The literal below is derived from the Dockerfile by
    # TestSmokeTestVendorCompletionsFloor; let that test tell you the number.
    _zsh_vendor_completions_check() {
        count=$(ls /usr/share/zsh/vendor-completions 2>/dev/null | wc -l)
        if [ "$count" -ge 20 ]; then
            echo "${count} files"
            return 0
        fi
        # Name the survivors on failure: a bare count cannot tell you which
        # generator stopped shipping.
        echo "only ${count} files: $(ls /usr/share/zsh/vendor-completions 2>/dev/null | tr "\n" " ")"
        return 1
    }

    # m. image locale is UTF-8 (ENV LANG=C.UTF-8 in the Dockerfile) — under
    # the debian-slim POSIX default, ZLE renders UTF-8 bytes as `<ffffffff>`.
    _zsh_locale_check() {
        [ "$(locale charmap 2>/dev/null)" = "UTF-8" ]
    }

    # n. a host zone the CLI injects as TZ resolves (tzdata in the Dockerfile);
    # debian-slim strips zoneinfo, under which any IANA name silently runs at
    # offset +0000. Match the offset, not %Z: an unknown zone still prints its
    # own leading name as the abbreviation. Positive match, so a `date` that
    # fails or prints nothing fails too. Europe/Rome is just a sample zone,
    # always at +0100 or +0200.
    _zsh_tz_check() {
        case "$(TZ=Europe/Rome date +%z 2>/dev/null)" in
            +0100|+0200) return 0 ;;
            *) return 1 ;;
        esac
    }

    # o. SHELL is in the image env (ENV SHELL=/bin/zsh in the Dockerfile).
    # Assert the environ of PID 1 (tini), not $SHELL: this body runs under
    # bash -c and bash fabricates SHELL from /etc/passwd when unset, which would
    # green a dropped ENV. Without it, tools that resolve their shell from
    # $SHELL alone (herdr panes, tmux) fall back to /bin/sh.
    _zsh_shell_env_check() {
        # -z: /proc/*/environ is NUL-separated, so -z makes one entry one line
        # and -x anchors the match to the whole entry.
        grep -qzx "SHELL=/bin/zsh" /proc/1/environ 2>/dev/null
    }

    # o2. a herdr.app terminal: herdr-core hands it a clean login env, and
    # zshrc restores the container env: STARSHIP_CONFIG, and PATH ending with
    # the main process PATH,
    # whole and in order (zshrc prepends later). A nested zsh keeps the entry
    # its parent added to PATH; a shell without HC_TERMINAL_ID imports nothing.
    _zsh_herdr_terminal_env_check() {
        main=$(pgrep -o -P 1) || return 1
        main_path=$(tr "\0" "\n" </proc/"$main"/environ | sed -n "s/^PATH=//p")
        [ -n "$main_path" ] || return 1
        result=$(env -i HOME=/home/toolbox PATH=/usr/bin:/bin HC_TERMINAL_ID=smoke \
            zsh -i -c "print -r -- \$STARSHIP_CONFIG:\$HC_TERMINAL_ID; print -r -- \$PATH" 2>/dev/null)
        [ "$(printf "%s\n" "$result" | head -1)" = "/etc/toolbox/starship.toml:smoke" ] || return 1
        case ":$(printf "%s\n" "$result" | sed -n 2p)" in *":$main_path") ;; *) return 1 ;; esac
        nested=$(env -i HOME=/home/toolbox PATH=/usr/bin:/bin HC_TERMINAL_ID=smoke \
            zsh -i -c "export PATH=/smoke-venv/bin:\$PATH; zsh -i -c \"print -r -- \\\$PATH\"" 2>/dev/null)
        case ":$nested:" in *":/smoke-venv/bin:"*) ;; *) return 1 ;; esac
        plain=$(env -i HOME=/home/toolbox PATH=/usr/bin:/bin \
            zsh -i -c "print -r -- \$STARSHIP_CONFIG" 2>/dev/null)
        [ -z "$plain" ]
    }

    # p. user config loader (ZSH-08) — a snippet dropped in
    # ~/.toolbox-state/zshrc.d is sourced by an interactive shell, and a
    # function it defines survives an alias of the same name.
    # The line ORDER below is the test. The function is defined while h is still
    # an alias, which parses only because the loader disabled alias expansion;
    # with unalias first, the alias is gone before line 2 is parsed and this
    # assertion passes even with the loader re-enabling expansion, proving
    # nothing beyond "the file was sourced". The unalias then lets the function
    # win at command position, which is what whence -w reads.
    _zsh_user_rc_check() {
        d=/home/toolbox/.toolbox-state/zshrc.d
        made=0
        if [ ! -d "$d" ]; then
            mkdir -p "$d" || return 1
            made=1
        fi
        f="$d/99-smoke-$$.zsh"
        printf "h() { print smoke; }\nunalias h 2>/dev/null\n" > "$f"
        result=$(zsh -i -c "whence -w h" 2>/dev/null)
        rm -f "$f"
        [ "$made" = 1 ] && rmdir "$d" 2>/dev/null
        [ "$result" = "h: function" ]
    }

    # p2. a stale compdump is rebuilt under the lock. While another process
    # holds it, a starting shell must leave the dump alone (OMZ deletes it, and
    # a shell reading it at that moment prints an error); once released, it
    # rebuilds. SIGKILL: an interactive zsh ignores SIGTERM. 4s: long enough to
    # reach OMZ, short of the 5s after which zshrc.sh goes on unlocked.
    _zsh_compdump_lock_check() {
        mkdir -p /home/toolbox/.toolbox-state || return 1
        dump=$(zsh -i -c "print -r -- \$ZSH_COMPDUMP" 2>/dev/null)
        [ -n "$dump" ] || { echo "    ZSH_COMPDUMP is empty"; return 1; }
        echo "# stale" > "$dump"
        zsh -f -c "zmodload zsh/system; : >> \$1.flock; zsystem flock \$1.flock || exit 1
            timeout -s KILL 4 zsh -i -c : </dev/null >/dev/null 2>&1; true" zsh "$dump" || return 1
        grep -qx "# stale" "$dump" || { echo "    dump touched while the lock was held"; return 1; }
        zsh -i -c : </dev/null >/dev/null 2>&1
        grep -q "^#omz revision:" "$dump" || { echo "    dump not rebuilt after release"; return 1; }
    }

    # q. update banner (session-reload). zshrc.sh is the only renderer of
    # the host-written update-check cache, and it has no Go coverage at all —
    # its behaviour is provable only here. Drive the precmd hook directly:
    # zsh -i -c never draws a prompt, so the hook would not fire on its own.
    # Each state seeds the cache and runs a fresh zsh, which is all the reset
    # the renderer needs: it prints once per distinct result per shell, and
    # the signature lives in the shell.
    # $2, when given, is exported as TOOLBOX_RELOAD_MARKER: its presence is how
    # the renderer decides between advising the reload and advising the old
    # exit-and-reopen, so both halves have to be drivable from here.
    _zsh_banner_seed() {
        local d=/home/toolbox/.toolbox-state
        mkdir -p "$d" || return 1
        printf "%s" "$1" > "$d/update-check"
    }
    _zsh_banner_render() {
        _zsh_banner_seed "$1" || return 1
        if [ -n "${2:-}" ]; then
            TOOLBOX_RELOAD_MARKER="$2" zsh -i -c "_toolbox_update_precmd" 2>/dev/null
        else
            env -u TOOLBOX_RELOAD_MARKER zsh -i -c "_toolbox_update_precmd" 2>/dev/null
        fi
    }
    _zsh_banner_cleanup() {
        rm -f /home/toolbox/.toolbox-state/update-check
    }

    # q1. Nothing to report renders nothing. The silent state is the one a
    # regression turns into a banner on every prompt.
    _zsh_banner_none_check() {
        out=$(_zsh_banner_render "image_update=0
image_latest=sha256:aaa
image_state=none
cli_update=0
cli_latest=
")
        _zsh_banner_cleanup
        test -z "$out" || { echo "    expected silence, got: $out"; return 1; }
    }

    # q2. The bytes landed and this session predates them. The banner states a
    # fact and names the command; it must NOT prescribe an exit, and it must
    # name the cost once, because the reload asks for no confirmation.
    _zsh_banner_ready_check() {
        out=$(_zsh_banner_render "image_update=1
image_latest=sha256:bbb
image_state=ready
cli_update=0
cli_latest=
" /home/toolbox/.toolbox-state/reload.toolbox-smoke)
        _zsh_banner_cleanup
        case "$out" in *"newer runtime image is downloaded"*) ;; *)
            echo "    got: $out"; return 1 ;;
        esac
        case "$out" in *toolbox-reload*) ;; *)
            echo "    banner does not name toolbox-reload: $out"; return 1 ;;
        esac
        case "$out" in *"recreates the container"*) ;; *)
            echo "    banner does not state the cost: $out"; return 1 ;;
        esac
        case "$out" in *agent*) echo "    banner promises something about the agent: $out"; return 1 ;; esac
    }

    # q2b. Without the capability marker the CLI is older than the command, so
    # advising the reload would advise a refusal. The pre-reload wording is
    # still true there — this is the half that regresses silently once the new
    # copy exists.
    _zsh_banner_ready_old_cli_check() {
        out=$(_zsh_banner_render "image_update=1
image_latest=sha256:bbb
image_state=ready
cli_update=0
cli_latest=
")
        _zsh_banner_cleanup
        case "$out" in *toolbox-reload*) echo "    advises a command this CLI lacks: $out"; return 1 ;; esac
        case "$out" in *"toolbox stop"*) return 0 ;; esac
        echo "    got: $out"; return 1
    }

    # q2b2. A herdr.app terminal lacks the marker whatever the CLI, and its
    # Shell is not reopened by `toolbox stop`: the advice is `toolbox herdr`.
    _zsh_banner_ready_herdr_check() {
        _zsh_banner_seed "image_update=1
image_latest=sha256:bbb
image_state=ready
cli_update=0
cli_latest=
" || return 1
        out=$(env -u TOOLBOX_RELOAD_MARKER HC_TERMINAL_ID=smoke TOOLBOX_HC_ENV_RESTORED=1 \
              zsh -i -c "_toolbox_update_precmd" 2>/dev/null)
        _zsh_banner_cleanup
        case "$out" in *toolbox-reload*|*"toolbox stop"*)
            echo "    advises a command that cannot work here: $out"; return 1 ;;
        esac
        case "$out" in *"toolbox herdr stop"*) return 0 ;; esac
        echo "    got: $out"; return 1
    }

    # q2c. One reload covers both axes, so both-axes is ONE line, and the brew
    # upgrade comes first: the reload re-execs the binary on disk, which is
    # what makes the chain work. Two lines here would read as two choices.
    _zsh_banner_both_axes_check() {
        out=$(_zsh_banner_render "image_update=1
image_latest=sha256:bbb
image_state=ready
cli_update=1
cli_latest=v9.9.9
" /home/toolbox/.toolbox-state/reload.toolbox-smoke)
        _zsh_banner_cleanup
        lines=$(printf "%s" "$out" | grep -c "toolbox:")
        [ "$lines" = "1" ] || { echo "    expected one line, got $lines: $out"; return 1; }
        case "$out" in *"brew upgrade"*) ;; *) echo "    no brew upgrade: $out"; return 1 ;; esac
        case "$out" in *toolbox-reload*) ;; *) echo "    no toolbox-reload: $out"; return 1 ;; esac
        case "$out" in *v9.9.9*) return 0 ;; esac
        echo "    no CLI version: $out"; return 1
    }

    # q2d. The cache is shared and only an attached `toolbox shell` rewrites
    # it: a Detached Shell terminal (herdr-core, Orca) has no host poller, so
    # a cli_update=1 left by the CLI the user just upgraded away from would
    # nag forever. The session knows the CLI that created it: a release that
    # is not newer than that one is no news, and an older session still is.
    _zsh_banner_cli_current_check() {
        local same older dev both
        _zsh_banner_seed "image_update=0
image_latest=sha256:eee
image_state=none
cli_update=1
cli_latest=v1.13.1
" || return 1
        same=$(TOOLBOX_CLI_VERSION=1.13.1 zsh -i -c "_toolbox_update_precmd" 2>/dev/null)
        older=$(TOOLBOX_CLI_VERSION=1.13.0 zsh -i -c "_toolbox_update_precmd" 2>/dev/null)
        dev=$(TOOLBOX_CLI_VERSION=dev zsh -i -c "_toolbox_update_precmd" 2>/dev/null)
        # Both axes with the CLI one dropped falls back to the image line.
        _zsh_banner_seed "image_update=1
image_latest=sha256:eee
image_state=ready
cli_update=1
cli_latest=v1.13.1
" || return 1
        both=$(env -u TOOLBOX_RELOAD_MARKER TOOLBOX_CLI_VERSION=1.13.1 zsh -i -c "_toolbox_update_precmd" 2>/dev/null)
        _zsh_banner_cleanup
        test -z "$same" || { echo "    CLI already at the release, got: $same"; return 1; }
        case "$older" in *v1.13.1*) ;; *) echo "    older CLI not told: $older"; return 1 ;; esac
        case "$dev" in *v1.13.1*) ;; *) echo "    unstamped CLI muted the banner: $dev"; return 1 ;; esac
        case "$both" in *v1.13.1*|*"brew upgrade"*) echo "    both axes still names the CLI: $both"; return 1 ;; esac
        case "$both" in *"newer runtime image is downloaded"*) ;; *) echo "    image line lost: $both"; return 1 ;; esac
    }

    # q3. The registry moved and the download keeps failing — the state the
    # host cannot report any other way, because its stdout is the users tty.
    _zsh_banner_unavailable_check() {
        out=$(_zsh_banner_render "image_update=0
image_latest=sha256:ccc
image_state=unavailable
cli_update=0
cli_latest=
")
        _zsh_banner_cleanup
        case "$out" in *"could not be downloaded"*) return 0 ;; esac
        echo "    got: $out"; return 1
    }

    # q3b. image_container names the container the image verdict is about.
    # The state mount is shared, so a cache may carry a verdict about another
    # container: a Detached Shell has no poller of its own, and two attached
    # sessions on different images take turns writing it. The image axis
    # renders only where image_container equals TOOLBOX_IMAGE_DIGEST; a cache
    # without the field (a CLI older than the image) renders as before, even
    # beside a set digest. $1 is the image_container line or empty, $2 the
    # image_state, $3 the session digest, $4 cli_update.
    _zsh_banner_container_render() {
        _zsh_banner_seed "image_update=$([ "$2" = ready ] && echo 1 || echo 0)
image_latest=sha256:fff
image_state=$2
${1:+$1
}cli_update=${4:-0}
cli_latest=v9.9.9
" || return 1
        env -u TOOLBOX_RELOAD_MARKER TOOLBOX_IMAGE_DIGEST="$3" zsh -i -c "_toolbox_update_precmd" 2>/dev/null
    }
    _zsh_banner_own_container_check() {
        out=$(_zsh_banner_container_render image_container=sha256:own ready sha256:own)
        _zsh_banner_cleanup
        case "$out" in *"newer runtime image is downloaded"*) return 0 ;; esac
        echo "    got: $out"; return 1
    }
    _zsh_banner_other_container_check() {
        local out both
        out=$(_zsh_banner_container_render image_container=sha256:other ready sha256:own)
        # The CLI axis is not about a container: it still renders alone.
        both=$(_zsh_banner_container_render image_container=sha256:other ready sha256:own 1)
        _zsh_banner_cleanup
        test -z "$out" || { echo "    rendered the verdict about another container: $out"; return 1; }
        case "$both" in *"runtime image"*) echo "    both axes kept the image half: $both"; return 1 ;; esac
        case "$both" in *"newer CLI (v9.9.9) is available"*) return 0 ;; esac
        echo "    CLI line lost: $both"; return 1
    }
    _zsh_banner_no_container_field_check() {
        out=$(_zsh_banner_container_render "" ready sha256:own)
        _zsh_banner_cleanup
        case "$out" in *"newer runtime image is downloaded"*) return 0 ;; esac
        echo "    got: $out"; return 1
    }
    _zsh_banner_unavailable_other_container_check() {
        out=$(_zsh_banner_container_render image_container=sha256:other unavailable sha256:own)
        _zsh_banner_cleanup
        test -z "$out" || { echo "    rendered the verdict about another container: $out"; return 1; }
    }

    # q4. Show-once is scoped to the shell and nowhere wider. Both halves are
    # the bug that scoping fixed: inside one shell a stable cache must not
    # re-nag at every prompt, and a NEW shell must still be told, because on
    # the connect branch the start-up refresh is never offered and the banner
    # is the only channel left. A signature parked on the shared state mount
    # satisfied the first half by breaking the second.
    _zsh_banner_scope_check() {
        local once again
        _zsh_banner_seed "image_update=1
image_latest=sha256:ddd
image_state=ready
cli_update=0
cli_latest=
" || return 1
        once=$(env -u TOOLBOX_RELOAD_MARKER zsh -i -c "_toolbox_update_precmd; _toolbox_update_precmd" 2>/dev/null | grep -c "toolbox:" || true)
        again=$(env -u TOOLBOX_RELOAD_MARKER zsh -i -c "_toolbox_update_precmd" 2>/dev/null | grep -c "toolbox:" || true)
        _zsh_banner_cleanup
        [ "$once" = "1" ] || { echo "    one shell rendered $once times, want 1"; return 1; }
        [ "$again" = "1" ] || { echo "    a new shell rendered $again times, want 1"; return 1; }
    }

    # r. toolbox-reload refuses when the host CLI is too old to have injected
    # TOOLBOX_RELOAD_MARKER. Both halves matter and only one is obvious: the
    # refusal text, and that the shell SURVIVES it. A guard that printed and
    # then exited would reproduce half the harm it exists to prevent — spending
    # the session for nothing — and that half regresses silently, so the probe
    # runs a second command and asserts its output arrives.
    _zsh_reload_refusal_check() {
        out=$(env -u TOOLBOX_RELOAD_MARKER TOOLBOX_CLI_VERSION=v0.0.0-test \
              zsh -i -c "toolbox-reload; print STILL_ALIVE" 2>&1)
        case "$out" in *"does not support reload"*) ;; *)
            echo "    no refusal in: $out"; return 1 ;;
        esac
        case "$out" in *STILL_ALIVE*) return 0 ;; esac
        echo "    refusal ended the shell: $out"; return 1
    }

    # r2. In a herdr.app terminal the marker is withheld by design, not by an
    # old CLI: the refusal must point at `toolbox herdr`, never at brew.
    # TOOLBOX_HC_ENV_RESTORED skips the env restore, which would otherwise
    # import the environment of this probe from the container main process.
    _zsh_reload_herdr_refusal_check() {
        out=$(env -u TOOLBOX_RELOAD_MARKER HC_TERMINAL_ID=smoke TOOLBOX_HC_ENV_RESTORED=1 \
              zsh -i -c "toolbox-reload; print STILL_ALIVE" 2>&1)
        case "$out" in *"does not support reload"*)
            echo "    blames the CLI in a herdr.app terminal: $out"; return 1 ;;
        esac
        case "$out" in *"toolbox herdr stop"*STILL_ALIVE*) return 0 ;; esac
        echo "    no herdr refusal, or it ended the shell: $out"; return 1
    }

    # r3. A profiled Herdr Core Shell (machine toolbox-<profile>) is reached
    # only with its --profile, and the default one needs none. The raw profile
    # name is not in the container (the machine name is sanitized), so the
    # advice asks for the same --profile rather than spelling one.
    _zsh_reload_herdr_profile_check() {
        local profiled plain
        profiled=$(env -u TOOLBOX_RELOAD_MARKER HC_TERMINAL_ID=smoke TOOLBOX_HC_ENV_RESTORED=1 \
              TOOLBOX_HERDR_MACHINE=toolbox-work zsh -i -c "toolbox-reload" 2>&1)
        plain=$(env -u TOOLBOX_RELOAD_MARKER HC_TERMINAL_ID=smoke TOOLBOX_HC_ENV_RESTORED=1 \
              TOOLBOX_HERDR_MACHINE=toolbox zsh -i -c "toolbox-reload" 2>&1)
        case "$profiled" in *--profile*) ;; *)
            echo "    profiled Shell, no --profile: $profiled"; return 1 ;;
        esac
        case "$plain" in *--profile*)
            echo "    default Shell asked for a --profile: $plain"; return 1 ;;
        esac
    }

    # Run the assertions in order. The per-plugin loop expands to 4 entries.
    _zsh_assert "binary"                       _zsh_binary_check
    _zsh_assert "oh-my-zsh.sh"                 _zsh_omz_sh_check
    for p in zsh-autosuggestions zsh-syntax-highlighting zsh-completions fzf-tab; do
        _plugin_named_check() { _zsh_plugin_check "$p"; }
        _zsh_assert "plugin/${p}"              _plugin_named_check
    done
    _zsh_assert "omz world-writable"           _zsh_omz_perms_check
    _zsh_assert "omz .git retained"            _zsh_omz_git_check
    _zsh_assert "fzf binary"                   _zsh_fzf_check
    _zsh_assert "zoxide binary"                _zsh_zoxide_check
    _zsh_assert "/etc/zsh/zshrc ZSH_DISABLE_COMPFIX" _zsh_zshrc_compfix_check
    _zsh_assert "interactive shell clean"      _zsh_interactive_clean_check
    _zsh_assert "HISTFILE"                     _zsh_histfile_check
    _zsh_assert "18 plugins loaded"            _zsh_plugin_count_check
    _zsh_assert "alias tf=tofu"                _zsh_alias_tf_check
    _zsh_assert "zoxide z function"            _zsh_z_function_check
    _zsh_assert "atuin local history integration" _zsh_atuin_local_check
    _zsh_assert "vendor-completions floor"     _zsh_vendor_completions_check
    _zsh_assert "locale charmap UTF-8"         _zsh_locale_check
    _zsh_assert "timezone data resolves"       _zsh_tz_check
    _zsh_assert "SHELL=/bin/zsh image env"     _zsh_shell_env_check
    _zsh_assert "herdr.app terminal env"       _zsh_herdr_terminal_env_check
    _zsh_assert "zshrc.d user config loader"   _zsh_user_rc_check
    _zsh_assert "compdump rebuild lock"        _zsh_compdump_lock_check
    _zsh_assert "update banner silent"         _zsh_banner_none_check
    _zsh_assert "update banner ready"          _zsh_banner_ready_check
    _zsh_assert "update banner ready, old CLI" _zsh_banner_ready_old_cli_check
    _zsh_assert "update banner ready, herdr terminal" _zsh_banner_ready_herdr_check
    _zsh_assert "update banner both axes"      _zsh_banner_both_axes_check
    _zsh_assert "update banner CLI already current" _zsh_banner_cli_current_check
    _zsh_assert "update banner unavailable"    _zsh_banner_unavailable_check
    _zsh_assert "update banner ready, own container" _zsh_banner_own_container_check
    _zsh_assert "update banner silent, other container" _zsh_banner_other_container_check
    _zsh_assert "update banner ready, no container field" _zsh_banner_no_container_field_check
    _zsh_assert "update banner unavailable, other container" _zsh_banner_unavailable_other_container_check
    _zsh_assert "update banner shown per shell" _zsh_banner_scope_check
    _zsh_assert "toolbox-reload refuses without marker" _zsh_reload_refusal_check
    _zsh_assert "toolbox-reload refuses in herdr terminal" _zsh_reload_herdr_refusal_check
    _zsh_assert "toolbox-reload names the profile in herdr" _zsh_reload_herdr_profile_check
}

# playwright-cli per-repo skill install (functional, offline). `playwright-cli
# install --skills` copies the skill templates bundled in the package into
# `$CWD/.claude/skills/playwright-cli/`. The generic *.md weight-prune in the
# Dockerfile would empty those templates unless it spares them, so this asserts
# the install lands a non-empty SKILL.md + populated references in a throwaway
# CWD — guarding both the prune exclusion and the per-repo install path.
_pw_skill_check() {
    local d skill refs n
    d=$(mktemp -d) || return 1
    ( cd "$d" && playwright-cli install --skills claude ) >/dev/null 2>&1 || { rm -rf "$d"; return 1; }
    skill="$d/.claude/skills/playwright-cli/SKILL.md"
    refs="$d/.claude/skills/playwright-cli/references"
    test -s "$skill" || { rm -rf "$d"; return 1; }
    n=$(find "$refs" -type f 2>/dev/null | wc -l)
    rm -rf "$d"
    [ "$n" -ge 1 ] || return 1
    echo "install --skills populated SKILL.md + ${n} references in CWD"
}

# init.d/37-agent-guardrails.sh against a throwaway Claude state: the hook must
# land in PreToolUse. Double quotes only (single-quoted body).
_guardrails_wiring_check() {
    local h rc
    h=$(mktemp -d) || return 1
    mkdir -p "$h/.claude"
    HOME="$h" CLAUDE_CONFIG_DIR="$h/.claude" bash /usr/local/lib/toolbox/init.d/37-agent-guardrails.sh >/dev/null 2>&1
    jq -e --arg g "$(. /usr/local/lib/toolbox/agent-topology-lib.sh && printf %s "$toolbox_guardrails_bin")" "[.hooks.PreToolUse[]?.hooks[]?.command] | index(\$g) != null" "$h/.claude/settings.json" >/dev/null 2>&1
    rc=$?
    rm -rf "$h"
    [ "$rc" -eq 0 ] && echo "wired into PreToolUse"
}

# init.d/65-atuin.sh against a throwaway home where Claude Code and pi are
# persistent: its agent-history installs run non-fatal and silent, so a broken
# one shows only here. $1 is claude or pi.
_atuin_hooks_check() {
    local h rc
    h=$(mktemp -d) || return 1
    mkdir -p "$h/.claude" "$h/.pi"
    HOME="$h" CLAUDE_CONFIG_DIR="$h/.claude" ATUIN_CONFIG_DIR="$h/.atuin" bash /usr/local/lib/toolbox/init.d/65-atuin.sh >/dev/null 2>&1
    case "$1" in
        claude) jq -e --arg c "/usr/local/bin/atuin hook claude-code" ".hooks as \$h | [\"PreToolUse\", \"PostToolUse\", \"PostToolUseFailure\"] | all(any(\$h[.][]?.hooks[]?.command; . == \$c))" "$h/.claude/settings.json" >/dev/null 2>&1 ;;
        pi) grep -qF "/usr/local/bin/atuin" "$h/.pi/agent/extensions/atuin.ts" 2>/dev/null ;;
        *) false ;;
    esac
    rc=$?
    rm -rf "$h"
    [ "$rc" -eq 0 ] && echo "installed for $1"
}

# The pi guardrails extension, loaded by node with a stand-in pi: it must block
# `git commit -a` through the real hook and let `git status` through.
_pi_guardrails_check() {
    node -e "import(\"/usr/local/lib/toolbox/pi/agent-guardrails.ts\").then(m=>{let h;m.default({on:(e,f)=>{h=f}});const b=h({toolName:\"bash\",input:{command:\"git commit -a\"}},{cwd:\"/\"});const p=h({toolName:\"bash\",input:{command:\"git status\"}},{cwd:\"/\"});process.exit(b&&b.block&&!p?0:1)})" 2>/dev/null \
        && echo "blocks git commit -a, passes git status"
}

# The chromium apt deps are frozen as a literal list in the base apt layer of
# the Dockerfile, but the set playwright needs is derived from the playwright
# version — a Renovate bump can move it with no edit there. A missing lib does
# not fail the build: it ships a browser that will not start, behind a green
# pipeline. So ask playwright whether the set is complete. --dry-run exits 0 and
# says so when it is; anything else means the list has drifted and must be
# re-derived (the Dockerfile comment records how).
#
# The one tolerated absence is xvfb (headed only, left out on purpose — ADR
# 0016 amendment). The image bakes no apt lists, so apt reports each missing
# package as its own "E:" line ("Unable to locate package", or "has no
# installation candidate" for one dpkg still knows). The only E: line allowed
# is "Unable to locate package xvfb" — the form xvfb takes because nothing in
# the image ever installed it. Any other E: line, or output in another shape
# (apt lists present, a playwright error), still fails.
_pw_deps_check() {
    local out first
    out=$(playwright install-deps --dry-run chromium 2>&1)
    first=$(printf "%s" "$out" | head -1)
    case "$out" in
        *"All system dependencies are installed"*)
            echo "install-deps --dry-run: chromium dep set complete"
            return 0 ;;
    esac
    if [ "$(printf "%s\n" "$out" | grep "^E: ")" = "E: Unable to locate package xvfb" ]; then
        echo "install-deps --dry-run: chromium dep set complete (xvfb deliberately absent)"
        return 0
    fi
    echo "install-deps --dry-run reports: ${first}"
    return 1
}

# pre-commit is driven by git, through the hook `pre-commit install` writes:
# --version stays green when a bump breaks that path. A throwaway repo with a
# local script hook must let a clean commit through and refuse one carrying TODO.
# No outside git config: a host ~/.gitconfig (smoke-one) may sign commits, and an
# agent GIT_CONFIG_* set or a git -c (GIT_CONFIG_PARAMETERS) may carry
# core.hooksPath; either reddens a working hook.
_pre_commit_hook_check() {
    local d out
    d=$(mktemp -d) || return 1
    out=$( export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 && unset GIT_CONFIG_COUNT GIT_CONFIG_PARAMETERS \
        && cd "$d" && git init -q && git config user.email smoke@toolbox && git config user.name smoke \
        && printf "%s\n" "#!/bin/sh" "! grep -n TODO \"\$@\"" > check.sh && chmod +x check.sh \
        && printf "%s\n" "repos:" "- repo: local" "  hooks:" "  - id: no-todo" "    name: no-todo" \
            "    entry: ./check.sh" "    language: script" "    files: \\.txt\$" > .pre-commit-config.yaml \
        && pre-commit install >/dev/null 2>&1 \
        && echo ok > a.txt && git add -A && git commit -qm good >/dev/null 2>&1 \
        && echo TODO > b.txt && git add b.txt && ! git commit -qm bad >/dev/null 2>&1 \
        && echo gated )
    rm -rf "$d"
    [ "$out" = gated ] || return 1
    echo "installed hook passes a clean commit, refuses a TODO one"
}

# Language servers are consumed over LSP by the Claude Code plugins, not run
# by hand, so `--version` proves nothing about them: a bump can keep the binary
# alive while the server can no longer start (the typescript major that dropped
# tsserver.js did exactly that behind a green build). This sends a real LSP
# initialize from an empty workspace and fails on an error response, a dead
# server or no answer within 30s. No dollar signs in the node source: the
# inner bash would expand them.
_lsp_init_check() {
    local d rc
    d=$(mktemp -d) || return 1
    ( cd "$d" && node -e "
const cp=require(\"child_process\");const a=process.argv.slice(1);
const p=cp.spawn(a[0],a.slice(1));const done=(c,s)=>{console.log(s);p.kill();process.exit(c)};
setTimeout(()=>done(1,\"no initialize response within 30s\"),30000);
p.on(\"error\",e=>done(1,e.message));
let b=Buffer.alloc(0);
p.stdout.on(\"data\",d=>{b=Buffer.concat([b,d]);for(;;){const i=b.indexOf(\"\r\n\r\n\");if(i<0)return;
const n=+/Content-Length: (\d+)/i.exec(b.subarray(0,i).toString())[1];if(b.length<i+4+n)return;
const m=JSON.parse(b.subarray(i+4,i+4+n).toString());b=b.subarray(i+4+n);
if(m.id===1)done(m.error?1:0,m.error?m.error.message:\"initialize ok\")}});
const r=JSON.stringify({jsonrpc:\"2.0\",id:1,method:\"initialize\",params:{processId:process.pid,rootUri:\"file://\"+process.cwd(),capabilities:{}}});
p.stdin.write(\"Content-Length: \"+Buffer.byteLength(r)+\"\r\n\r\n\"+r);
" "$@" ); rc=$?
    rm -rf "$d"
    return $rc
}

# The Vue plugin nested beside the language server tsserver is inert until a
# project tsconfig names it, and its pin and the tsserver pin move
# independently, so a load check proves nothing about it working. This builds
# a Vue app in a subfolder of the workspace root (no workspace typescript, so
# the nested tsserver serves it), opens a .ts that imports a .vue next to a
# control error, and fails if the import reports TS2307 or no diagnostics carry
# the control error within 60s. Same quoting rules as _lsp_init_check.
_vue_ts_plugin_check() {
    local d rc
    d=$(mktemp -d) || return 1
    ( cd "$d" && node -e "
const cp=require(\"child_process\"),fs=require(\"fs\"),path=require(\"path\");
const app=path.join(process.cwd(),\"app\");fs.mkdirSync(app);
fs.writeFileSync(path.join(app,\"tsconfig.json\"),JSON.stringify({compilerOptions:{strict:true,module:\"ESNext\",moduleResolution:\"bundler\",noEmit:true,plugins:[{name:\"@vue/typescript-plugin\"}]},include:[\"*.ts\",\"*.vue\"]}));
fs.writeFileSync(path.join(app,\"Foo.vue\"),\"<script setup lang=\\\"ts\\\">\ndefineProps<{ msg: string }>()\n</script>\n\");
const f=path.join(app,\"a.ts\"),uri=\"file://\"+f;
fs.writeFileSync(f,\"import Foo from \\\"./Foo.vue\\\"\nexport const c = Foo\nexport const n: number = \\\"x\\\"\n\");
const p=cp.spawn(\"typescript-language-server\",[\"--stdio\"]);const done=(c,s)=>{console.log(s);p.kill();process.exit(c)};
setTimeout(()=>done(1,\"no diagnostics with the control error within 60s\"),60000);
p.on(\"error\",e=>done(1,e.message));
const send=o=>{const r=JSON.stringify(Object.assign({jsonrpc:\"2.0\"},o));p.stdin.write(\"Content-Length: \"+Buffer.byteLength(r)+\"\r\n\r\n\"+r)};
let b=Buffer.alloc(0);
p.stdout.on(\"data\",d=>{b=Buffer.concat([b,d]);for(;;){const i=b.indexOf(\"\r\n\r\n\");if(i<0)return;
const n=+/Content-Length: (\d+)/i.exec(b.subarray(0,i).toString())[1];if(b.length<i+4+n)return;
const m=JSON.parse(b.subarray(i+4,i+4+n).toString());b=b.subarray(i+4+n);
if(m.id===1){if(m.error)done(1,m.error.message);send({method:\"initialized\",params:{}});
send({method:\"textDocument/didOpen\",params:{textDocument:{uri:uri,languageId:\"typescript\",version:1,text:fs.readFileSync(f,\"utf8\")}}})}
else if(m.method===\"textDocument/publishDiagnostics\"&&m.params.uri===uri){const c=m.params.diagnostics.map(x=>x.code);
if(c.includes(2322))done(c.includes(2307)?1:0,c.includes(2307)?\"TS2307 on the .vue import\":\".vue import resolved\")}
else if(m.id!==undefined&&m.method)send({id:m.id,result:null})}});
send({id:1,method:\"initialize\",params:{processId:process.pid,rootUri:\"file://\"+process.cwd(),capabilities:{textDocument:{publishDiagnostics:{}}}}});
" ); rc=$?
    rm -rf "$d"
    return $rc
}

check_required "node"       node --version
check_required "npm"        npm --version
# NODE_OPTIONS=--dns-result-order=ipv4first must make a localhost listen bind
# IPv4 127.0.0.1 (not ::1), or OAuth CLIs (cf/wrangler/codex) are unreachable
# through the IPv4-only loopback bridge. See docs/commands.md#loopback-bridge.
# Escaped double quotes only: see the single-quote note after this body.
check_required "node localhost binds IPv4" node -e "const s=require(\"net\").createServer();s.listen(0,\"localhost\",()=>{const a=s.address();s.close();console.log(a.address);process.exit(a.family===\"IPv4\"?0:1)})"
check_required "socat"      sh -c "socat -V 2>&1 | head -n1"
check_required "python3"    python3 --version
# Agent guardrails hook: blocks `git commit -a` with exit 2, lets `git commit -m`
# through. bash, not sh: Agent Topology is bash. The Codex wiring is held by
# codex-hooks-check.sh below.
check_required "agent guardrails hook" bash -c '"'"'. /usr/local/lib/toolbox/agent-topology-lib.sh; g=$toolbox_guardrails_bin; printf "%s" "{\"tool_input\":{\"command\":\"git commit -m x\"}}" | "$g" && { printf "%s" "{\"tool_input\":{\"command\":\"git commit -a\"}}" | "$g" 2>/dev/null; test $? -eq 2; }'"'"'
check_required "agent guardrails wired for claude" _guardrails_wiring_check
check_required "agent guardrails pi extension" _pi_guardrails_check
# Debian ships ensurepip in python3.13-venv (pulled by python3-venv); without it `python3 -m venv` fails.
check_required "python3 ensurepip + venv" sh -c "python3 -m ensurepip --version && d=\$(mktemp -d) && python3 -m venv \"\$d/v\" && \"\$d/v/bin/pip\" --version; rc=\$?; rm -rf \"\$d\"; exit \$rc"
check_required "git"        git --version
check_required "rg"         rg --version
check_required "make"       make --version
check_required "dig"        dig -v
check_required "telnet"     telnet --version
check_required "nc"         nc -h
check_required "tini"       /usr/bin/tini --version
check_required "vi"         vi --version
check_required "certutil"   sh -c "command -v certutil"
check_required "xterm-ghostty terminfo" sh -c "infocmp xterm-ghostty >/dev/null && echo present"
# The shared transport every bridge shim sources; the state-dir constant
# lives here (not in the shims), so this is where the marker is asserted.
check_required "agent-topology-lib" sh -c "test -r /usr/local/lib/toolbox/agent-topology-lib.sh && grep -q toolbox_agent_names /usr/local/lib/toolbox/agent-topology-lib.sh && echo present"
check_required "toolbox-refresh" sh -c "test -x /usr/local/bin/toolbox-refresh && grep -q toolbox_sync_skill /usr/local/bin/toolbox-refresh && echo present"
check_required "bridge-lib" sh -c "test -r /usr/local/lib/toolbox/bridge-lib.sh && grep -q /home/toolbox/.toolbox/browser /usr/local/lib/toolbox/bridge-lib.sh && grep -q unix-socket /usr/local/lib/toolbox/bridge-lib.sh && echo present"
check_required "xdg-open wrapper" sh -c "test -x /usr/local/bin/xdg-open && head -n1 /usr/local/bin/xdg-open | grep -q '"'"'^#!/bin/sh'"'"' && grep -q bridge-lib.sh /usr/local/bin/xdg-open && echo present"
check_required "xdg-open symlinks" sh -c "test -L /usr/local/bin/open && test -L /usr/local/bin/x-www-browser && test -L /usr/local/bin/sensible-browser && test -L /usr/local/bin/gnome-open && test -L /usr/local/bin/www-browser && echo present"
# Editor shims must be the bridge wrappers (bridge-lib marker), not a real
# code/codium binary that shadowed them — a dropped COPY fails here too.
check_required "editor shims" sh -c "test -x /usr/local/bin/code && test -L /usr/local/bin/codium && grep -q bridge-lib.sh /usr/local/bin/code && grep -q bridge-lib.sh /usr/local/bin/codium && echo present"
# Proximo shim must be the bridge wrapper (bridge-lib marker) — proximo never
# ships as a real binary in the image; a dropped COPY fails here too.
check_required "proximo shim" sh -c "test -x /usr/local/bin/proximo && grep -q bridge-lib.sh /usr/local/bin/proximo && echo present"
# ~/.local/bin last on PATH (docs/internals/image-build.md).
check_required "~/.local/bin last on PATH" sh -c "case \$PATH in *:/home/toolbox/.local/bin) echo last ;; esac"
# Host Terminal Relay shim: a bridge wrapper too, never the herdr-core hc binary.
check_required "hc-host shim" sh -c "test -x /usr/local/bin/hc-host && grep -q bridge-lib.sh /usr/local/bin/hc-host && echo present"
# proximo-hosts owns the /etc/hosts projection (no flag invocation — running it
# would mutate /etc/hosts). Assert both the effective inventory and legacy label
# paths ship, so a dropped or stale COPY fails here too.
check_required "proximo-hosts" sh -c "test -x /usr/local/bin/proximo-hosts && grep -q routes.json /usr/local/bin/proximo-hosts && grep -q proximo.hosts /usr/local/bin/proximo-hosts && echo present"
# entrypoint performs the bounded startup sync before launching the watcher,
# gated on the projection marker or legacy CA signal — assert both halves.
check_required "proximo-hosts startup and watcher wired" sh -c "grep -q timeout /usr/local/bin/entrypoint && grep -q proximo-hosts.--watch /usr/local/bin/entrypoint && test -x /usr/local/bin/proximo-hosts-stamp && echo present"
# entrypoint carries the generic CA-trust block (gated on /etc/toolbox/certs,
# beside the proximo block) — assert the wiring is present. No init.d bijection
# or completion count edit: it ties to no catalog tool.
check_required "global CA trust wired" sh -c "grep -q /etc/toolbox/certs /usr/local/bin/entrypoint && echo present"
# git-credential-toolbox is the bridge credential helper (bridge-lib marker) —
# forwards the git credential protocol to the host store; a dropped COPY fails
# here too.
check_required "git-credential-toolbox shim" sh -c "test -x /usr/local/bin/git-credential-toolbox && grep -q bridge-lib.sh /usr/local/bin/git-credential-toolbox && echo present"
# Sound shim: `paplay` is the name herdr probes for, and nothing calls it — so
# the only thing that can testify it is the bridge wrapper (and not a real
# PulseAudio client, which the image must never grow) is this check.
check_required "paplay shim" sh -c "test -x /usr/local/bin/paplay && grep -q bridge-lib.sh /usr/local/bin/paplay && echo present"
# ...and that it still refuses an argv herdr would never send. `paplay <file>`
# is the whole surface; anything else is a usage error, which is the one
# message this shim is allowed to print.
check_required "paplay usage error" sh -c "/usr/local/bin/paplay one two >/dev/null 2>&1; test \$? -eq 2 && echo exit2"
# CHROME_PATH names the Playwright Chromium wrapper, and the wrapper execs the
# real browser: init.d filled the cache before this block, a sync the script
# requires after it. A moved package exits 1, a missing node 127, a browser not
# downloaded 3.
check_required "playwright-chromium wrapper" sh -c "test \"\$CHROME_PATH\" = /usr/local/bin/playwright-chromium && /usr/local/bin/playwright-chromium --version"
# entrypoint registers the credential helper in the system gitconfig when the
# bridge is installed — assert the wiring is present.
check_required "git credential helper wired" sh -c "grep -q 'credential.helper' /usr/local/bin/entrypoint && grep -q git-credential-toolbox /usr/local/bin/entrypoint && echo present"
# entrypoint registers git safe.directory — a runtime check, not a grep, and
# behavioural rather than a config read: a bind-mounted directory transiently
# reports uid 0 while its contents keep the host uid, and git then refuses the
# worktree. Asserted against a worktree root that is BOTH foreign-uid and at a
# path nothing could have enumerated at boot, because the repositories that need
# covering are created after it — `claude plugin update` clones each git-subdir
# plugin under a generated name in ~/.claude/plugins/cache. On the git this image
# ships, only an exact path or the wildcard matches there; a grep for a named
# path would pass while that case still failed.
check_required "safe.directory covers an unenumerated foreign-uid repo" sh -c "d=\$(mktemp -d)/temp_subdir_probe.clone; mkdir -p \"\$d\" && git init -q \"\$d\" && sudo chown 0:0 \"\$d\" && git -C \"\$d\" rev-parse --is-inside-work-tree"
# The Dockerfile pins http.version, without which most clones and fetches from
# github fail (docs/internals/image-build.md#system-git-settings). Asserted as a
# config read and not behaviourally, unlike the check above: the failure needs a
# real HTTP/2 peer, which would add a git host to the one network call this
# smoke test makes (docs/internals/image-build.md#why-the-assertions-are-needle-shaped-here),
# and the failure is intermittent enough that a behavioural check would pass
# on the lucky runs.
# Reproduce by hand instead, from a shell with every GIT_CONFIG_* cleared:
#   git -c http.version=HTTP/2 ls-remote https://github.com/git/git
check_required "git http.version pinned" sh -c "test \"\$(git config --system --get http.version)\" = HTTP/1.1 && echo HTTP/1.1"
# Host-only credential-helper names alias to the bridge shim so a host
# ~/.gitconfig naming osxkeychain/manager/libsecret resolves with no warning.
# Must be symlinks to git-credential-toolbox — NEVER shadow the built-in
# store/cache helpers, so those two are deliberately absent here.
check_required "git credential helper stubs" sh -c "for h in osxkeychain manager manager-core libsecret; do test -L /usr/local/bin/git-credential-\$h && test \"\$(readlink /usr/local/bin/git-credential-\$h)\" = /usr/local/bin/git-credential-toolbox || exit 1; done; ! test -L /usr/local/bin/git-credential-store && ! test -L /usr/local/bin/git-credential-cache && echo present"
# Android toolchain (ADR 0017): the installer and its sourced env ship, and
# the Foreign-Arch Runtime links are arm64-only. On amd64 the library
# directory must be the real one and /lib64 the distro link to usr/lib64
# (merged /usr), never ours. On arm64 the targets are compared, not just the
# link type: the runtime link dangles until android-sdk-install fills the bind,
# so readlink is the only way to catch a wrong one. CI runs this on both arches.
check_required "android-sdk-install" sh -c "test -x /usr/local/bin/android-sdk-install && command -v android-sdk-install >/dev/null && command -v flock >/dev/null && test -r /usr/local/lib/toolbox/android-env.sh && echo present"
check_required "foreign-arch links arm64-only" sh -c "if [ \"\$(dpkg --print-architecture)\" = amd64 ]; then ! test -L /usr/lib/x86_64-linux-gnu && test \"\$(readlink /lib64)\" = usr/lib64 && test -x /lib64/ld-linux-x86-64.so.2 && echo real loader; else test \"\$(readlink /usr/lib/x86_64-linux-gnu)\" = /home/toolbox/.android-sdk/x86_64-runtimes/current && test \"\$(readlink /lib64)\" = /usr/lib/x86_64-linux-gnu && echo links; fi"
check_required "BROWSER env"       sh -c "test \"\$BROWSER\" = xdg-open && echo present"
check_required "sudo setuid"       sh -c "command -v sudo >/dev/null && test -u \"\$(command -v sudo)\" && echo present"

check_optional  "pnpm"      pnpm     pnpm --version
check_optional  "bun"       bun      bun --version
check_optional  "claude"    claude   claude --version
# /usr/local/bin/claude is the bin/claude wrapper, not the npm symlink.
# Behaviour: internal/build/claude_wrapper_test.go.
# NB: no nested sh -c: its script would need single quotes inside this body.
check_optional  "claude DO_NOT_TRACK wrapper" claude grep -c "env -u DO_NOT_TRACK" /usr/local/bin/claude
check_optional  "claude Orca plugin filter" claude grep -c "ORCA_PANE_KEY" /usr/local/bin/claude
check_optional  "codex"     codex    codex --version
check_optional  "pi"        pi       pi --version
# pi honours neither DO_NOT_TRACK nor the image-wide update-check suppression,
# so its two knobs are the only thing standing between a bundled pi and a
# startup telemetry ping plus a release poll it could never act on (the CLI
# lives under root-owned /usr/local/lib). They are set in the final stage, not
# in `fetch-pi` — a fetch stage contributes through COPY --from, which carries
# filesystem and not image metadata — which is exactly the kind of split a
# refactor drops on the floor. Same shape as the BROWSER env check below.
check_optional  "pi env knobs" pi sh -c "test \"\$PI_TELEMETRY\" = 0 && test \"\$PI_SKIP_VERSION_CHECK\" = 1 && echo present"
check_optional  "codegraph" codegraph codegraph --version
# Wrapper sets GIT_OPTIONAL_LOCKS=0 so a background git status run by
# codegraph never holds index.lock while the developer runs git (#1262) — see
# fetch-codegraph.
check_optional  "codegraph optional-locks wrapper" codegraph grep -c "env GIT_OPTIONAL_LOCKS=0" /usr/local/bin/codegraph
check_optional  "pyright"   pyright-langserver pyright --version
check_optional  "pyright LSP initialize" pyright-langserver _lsp_init_check pyright-langserver --stdio
check_optional  "typescript-language-server" typescript-language-server typescript-language-server --version
check_optional  "typescript-language-server LSP initialize" typescript-language-server _lsp_init_check typescript-language-server --stdio
check_optional  "vue typescript-plugin resolves .vue imports" typescript-language-server _vue_ts_plugin_check
check_optional  "tsc"       tsc      tsc --version
check_optional  "playwright" playwright playwright --version
check_optional  "playwright deps" playwright _pw_deps_check
check_optional  "playwright-cli" playwright-cli playwright-cli --version
check_optional  "playwright-cli skill install" playwright-cli _pw_skill_check
check_optional  "uv"        uv       uv --version
check_optional  "kubectl"   kubectl  kubectl version --client
check_optional  "kubectx"   kubectx  kubectx --version
check_optional  "kubens"    kubens   kubens --version
check_optional  "helm"      helm     helm version --short
check_optional  "herdr"     herdr    herdr --version
check_optional  "tofu"      tofu     tofu version
check_optional  "gh"        gh       gh --version
check_optional  "glab"      glab     glab --version
check_optional  "glab flock shim" glab grep -c "flock -w 10 9" /usr/local/bin/glab
check_optional  "glab real binary" glab test -x /usr/local/libexec/glab
check_optional  "gws"       gws      gws --version
check_optional  "atuin"     atuin    atuin --version
check_optional  "atuin agent history for claude" atuin _atuin_hooks_check claude
check_optional  "atuin agent history for pi" atuin _atuin_hooks_check pi
check_optional  "worktrunk" wt       wt --version
# wt changes directory only through its shell function; this runs the init the
# zshrc evals, so a bump that breaks `wt config shell init zsh` fails here.
check_optional  "worktrunk shell integration" wt zsh -c '"'"'eval "$(wt config shell init zsh)" && whence -w wt | grep -x "wt: function"'"'"'
# wt refuses every git-backed command below its own git floor, which neither
# check above reaches; a real `wt list` fails when the git of the base image is too old.
check_optional  "worktrunk git floor" wt bash -c '"'"'d=$(mktemp -d) && trap "rm -rf \"$d\"" EXIT && cd "$d" && git init -q && git -c user.name=smoke -c user.email=smoke@localhost commit -q --allow-empty -m init && wt list'"'"'
# The post-merge cleanup: `wt step prune` must take a squash-merged branch, with
# the default branch moved on after the squash so the tree no longer matches,
# and keep an unmerged one, or merged branches pile up with nothing to clear them.
check_optional  "worktrunk prunes squash merges" wt bash -c '"'"'d=$(mktemp -d) && trap "rm -rf \"$d\"" EXIT && cd "$d" && g() { git -c user.name=smoke -c user.email=smoke@localhost "$@"; } && git init -q -b main && g commit -q --allow-empty -m init && g switch -q -c done && echo a >a && g add a && g commit -q -m a && g switch -q -c open main && echo b >b && g add b && g commit -q -m b && g switch -q main && g merge -q --squash done >/dev/null && g commit -q -m squash && echo c >c && g add c && g commit -q -m later && out=$(wt step prune --dry-run --min-age=0s --format=json) && printf "%s" "$out" | grep -q "\"branch\": *\"done\"" && ! printf "%s" "$out" | grep -q "\"branch\": *\"open\"" && echo "done pruned, open kept"'"'"'
# Same subcommand words as the agent marker hooks (_wt_marker_cmd, pi extension), which swallow errors.
check_optional  "worktrunk activity marker" wt bash -c '"'"'d=$(mktemp -d) && trap "rm -rf \"$d\"" EXIT && git init -q -b main "$d" && git -C "$d" -c user.name=smoke -c user.email=smoke@localhost commit -q --allow-empty -m init && m() { /usr/local/bin/wt -C "$d" list --format=json | jq -e ".items[] | select(.branch == \"main\") | .marker $1" >/dev/null; } && /usr/local/bin/wt -C "$d" config state marker set 🤖 >/dev/null 2>&1 && m "== \"🤖\"" && /usr/local/bin/wt -C "$d" config state marker clear >/dev/null 2>&1 && m "== null" && echo "set and cleared on main"'"'"'
# Global skills baked from the release of each tool; init.d syncs them into every
# agent. The build already fails on an empty one (`test -s`); this catches a
# COPY that dropped the tree.
check_optional  "worktrunk skill shipped" wt test -s /usr/local/share/toolbox/skills/worktrunk/SKILL.md
check_optional  "gh skill shipped" gh sh -c "test -s /usr/local/share/toolbox/skills/gh/SKILL.md && grep -q toolbox-gh-monitoring /usr/local/share/toolbox/skills/gh/SKILL.md && echo present"
check_optional  "glab skill shipped" glab test -s /usr/local/share/toolbox/skills/glab/SKILL.md
check_optional  "herdr skill shipped" herdr test -s /usr/local/share/toolbox/skills/herdr/SKILL.md
check_optional  "docker"    docker   docker --version
check_optional  "compose"   docker   docker compose version
check_optional  "gcloud"    gcloud   gcloud --version
check_optional  "gke-gcloud-auth-plugin" gke-gcloud-auth-plugin gke-gcloud-auth-plugin --version
check_optional  "azure"     az       az --version
check_optional  "oci"       oci      oci --version
check_optional  "pre-commit" pre-commit pre-commit --version
check_optional  "pre-commit hook" pre-commit _pre_commit_hook_check
check_optional  "graphify"  graphify sh -c '"'"'graphify --help >/dev/null && pip show graphifyy 2>/dev/null | grep ^Version:'"'"'
check_optional  "cf"        cf       cf --version
check_optional  "wrangler"  wrangler wrangler --version
check_optional  "sonar"     sonar    sonar --version
check_optional  "jq"        jq       jq --version
check_optional  "yq"        yq       yq --version
check_optional  "go"        go       go version
check_optional  "gopls"     gopls    gopls version
check_optional  "goimports" goimports sh -c '"'"'echo "" | goimports'"'"'
check_optional  "starship"  starship starship --version
check_optional  "bat"       bat      bat --version
check_optional  "brew"      brew     brew --version
check_optional  "fd"        fd       fd --version
check_optional  "eza"       eza      eza --version
check_optional  "shellcheck" shellcheck shellcheck --version
check_optional  "shfmt"     shfmt    shfmt --version
check_absent    "rtk"
check_optional  "tmux"      tmux     tmux -V

check_zsh

echo ""
echo "=== Results: ${PASS} passed, ${FAIL} failed, ${SKIP} skipped ==="
[ "$FAIL" -eq 0 ] || exit 1
' | tee "${SMOKE_LOG}"

# Every `docker run ... -c '` body in this file is one single-quoted argument.
# A single quote inside it, an apostrophe in a comment included, closes that
# quoting; unless it is reopened before any whitespace (as `'%A'` and `'"'"'`
# are), the host shell splits the words that follow and truncates the body.
# bash -n cannot see it. Write "the response
# of github", never the possessive. TestSmokeTestBodiesKeepTheirSingleQuotes
# (internal/build) names the offending line at go test time. A truncated body
# still exits 0, taking its own FAIL gate with it, so a broken image would
# smoke-test green: assert the body reached its last line instead of trusting
# its exit code.
grep -q "^=== Results:" "${SMOKE_LOG}" \
  || { echo "FAILED: the check block ended before its own Results line — its single-quoted body was truncated, so an unknown number of checks and the FAIL gate never ran"; exit 1; }
# The first container meets the shared Playwright cache empty, so its init.d
# must go through the Chromium sync a real first shell runs, and land it in the
# volume: without the sentinel there, every later container would sync again.
docker run --rm --entrypoint test -v "${PW_CACHE_VOLUME}:${PW_CACHE_PROBE}" "${IMAGE}" -f "${PW_CACHE_PROBE}/.toolbox-chromium-version" \
  || { echo "FAILED: no Chromium sentinel in the shared Playwright cache volume after the first container: the volume is mounted on ${PW_CACHE_DIR}, which is not where init.d synced, so every later container would download Chromium again"; exit 1; }

echo ""
echo "=== Signal handling check (SIGTERM propagates via tini) ==="
# Regression guard for the "docker stop hangs 10s then SIGKILLs" class of bugs:
# interactive zsh ignores SIGTERM when it owns the TTY, so without a proper
# PID-1 init (tini) the shell only dies via SIGKILL fallback. tini -g forwards
# signals to the process group so the shell exits clean.
cid=$(docker run -d -v "${PW_CACHE_MOUNT}" "${IMAGE}" sleep 3600)
CLEANUP_CID="$cid"
start=$(date +%s)
docker stop -t 10 "$cid" >/dev/null
elapsed=$(( $(date +%s) - start ))
if [ "$elapsed" -lt 5 ]; then
    echo "OK: container stopped in ${elapsed}s (no SIGKILL fallback)"
else
    echo "FAILED: container took ${elapsed}s — SIGTERM likely ignored (tini missing or misconfigured)"
    exit 1
fi
docker rm -f "$cid" >/dev/null 2>&1 || true
CLEANUP_CID=""

echo ""
echo "=== UID mapping check (runtime UID not baked in image) ==="
# Simulates macOS host UID (501) to verify the entrypoint gives it a passwd
# entry and hands the Homebrew bin/ to the runtime UID, and that the omz and
# Homebrew checkouts stay updatable by it. Without the entry,
# ssh aborts with "No user exists for uid 501" and every
# git-over-ssh operation fails.
docker run --rm --user 501:20 -v "${PW_CACHE_MOUNT}" "${IMAGE}" bash -c '
set -e
getent passwd "$(id -u)" >/dev/null || { echo "FAILED: no passwd entry for uid $(id -u)"; exit 1; }
ssh -V 2>&1 | grep -q OpenSSH || { echo "FAILED: ssh missing"; exit 1; }
ssh -o BatchMode=yes -o StrictHostKeyChecking=no -o ConnectTimeout=1 nonexistent.invalid true 2>&1 \
    | grep -q "No user exists for uid" && { echo "FAILED: ssh still reports missing uid"; exit 1; }
echo "OK: passwd entry present for uid $(id -u)"
# The name resolves to the runtime IDs, not the baked 1000: `chown toolbox` gives
# a path to the session user.
[ "$(id -u toolbox)" = "$(id -u)" ] || { echo "FAILED: toolbox resolves to uid $(id -u toolbox), not $(id -u)"; exit 1; }
[ "$(getent group toolbox | cut -d: -f3)" = "$(id -g)" ] || { echo "FAILED: group toolbox is not gid $(id -g)"; exit 1; }
[ "$(grep -c "^toolbox:" /etc/passwd)" -eq 1 ] || { echo "FAILED: more than one toolbox passwd entry"; exit 1; }
echo "OK: toolbox resolves to $(id -u):$(id -g)"
# brew post-installs chmod the prefix bin/, which only its owner can do.
brew_bin=/home/linuxbrew/.linuxbrew/bin
chmod "$(stat -c %a "$brew_bin")" "$brew_bin" \
    || { echo "FAILED: runtime uid cannot chmod the Homebrew bin/"; exit 1; }
echo "OK: uid $(id -u) can chmod the Homebrew bin/"
# The checkouts keep the layout omz update and brew update expect
# (docs/internals/image-build.md#updatable-checkouts).
brew_repo=/home/linuxbrew/.linuxbrew/Homebrew
omz_head=$(git -C /home/toolbox/.oh-my-zsh symbolic-ref --short HEAD 2>&1)
[ "$omz_head" = master ] || { echo "FAILED: oh-my-zsh HEAD is not on master: $omz_head"; exit 1; }
brew_fetch=$(git -C "$brew_repo" config remote.origin.fetch 2>&1)
[ "$brew_fetch" = "+refs/heads/*:refs/remotes/origin/*" ] || { echo "FAILED: Homebrew clone does not fetch branches: $brew_fetch"; exit 1; }
brew_head=$(git -C "$brew_repo" symbolic-ref refs/remotes/origin/HEAD 2>&1)
[ "$brew_head" = refs/remotes/origin/main ] || { echo "FAILED: Homebrew origin/HEAD is not origin/main: $brew_head"; exit 1; }
echo "OK: oh-my-zsh on master, Homebrew origin/HEAD set"
'

echo ""
echo "=== herdr.app terminal env source ==="
# The zshrc block paths the in-body `herdr.app terminal env` check never reaches. Each container sets
# one up; the probe is a herdr.app-like terminal: a docker exec (ppid 0, never
# a child of PID 1) with a stripped env and HC_TERMINAL_ID.
# → docs/internals/shell-start.md#herdrapp-terminal-env
# timeout runs inside the container, so a hung probe ends there with the exec;
# -k because an interactive zsh ignores the SIGTERM timeout sends first.
herdr_terminal() {
    docker exec "$1" timeout -k 5 60 env -i HOME=/home/toolbox PATH=/usr/bin:/bin HC_TERMINAL_ID=smoke \
        zsh -i -c "print -r -- \"\${$2-unset}\"" 2>&1
}
# expect_terminal <cid> <variable> <value> <failure>: the last line the probe prints.
expect_terminal() {
    out=$(herdr_terminal "$1" "$2") || { echo "FAILED: $4: the probe exited $? (124/137: its deadline): $out"; exit 1; }
    [ "$(printf '%s\n' "$out" | tail -1)" = "$3" ] || { echo "FAILED: $4: $out"; exit 1; }
}
# Main process: tini carries the container env, the process it starts exports
# over it, as entrypoint.sh does, plus a name export would refuse.
cid=$(docker run -d -e NODE_EXTRA_CA_CERTS=/smoke-pid1 -e TOOLBOX_RELOAD_MARKER=/smoke-marker \
    --entrypoint /usr/bin/tini "${IMAGE}" -g -- sh -c 'export NODE_EXTRA_CA_CERTS=/smoke-main; exec env smoke-bad=1 sleep 3600')
CLEANUP_CID="$cid"
expect_terminal "$cid" NODE_EXTRA_CA_CERTS /smoke-main "a herdr.app terminal did not take the main process env over PID 1"
# grep reads to EOF: -q would exit early, and with pipefail the writer's
# SIGPIPE could turn a match into a pass.
if herdr_terminal "$cid" NODE_EXTRA_CA_CERTS | grep smoke-bad >/dev/null; then
    echo "FAILED: a herdr.app terminal tried to export an invalid name"; exit 1
fi
expect_terminal "$cid" TOOLBOX_RELOAD_MARKER unset "a herdr.app terminal imported the reload marker"
docker rm -f "$cid" >/dev/null 2>&1 || true
echo "OK: env from the main process, reload marker and invalid name skipped"
# PID 1 fallback: a PID 1 with no child leaves pgrep empty.
cid=$(docker run -d --entrypoint sleep "${IMAGE}" 3600)
CLEANUP_CID="$cid"
expect_terminal "$cid" STARSHIP_CONFIG /etc/toolbox/starship.toml "with no main process the terminal did not fall back to PID 1"
docker rm -f "$cid" >/dev/null 2>&1 || true
CLEANUP_CID=""
echo "OK: PID 1 fallback when PID 1 has no child"

echo ""
echo "=== Agent instructions (Claude Code, Codex, pi) ==="
# One source, three delivery paths: Claude Code's managed CLAUDE.md, Codex's
# /etc/codex/config.toml, pi's extension behind the bin/pi wrapper. A dropped
# COPY or a moved path leaves that agent mounting container-local dirs.
# pi --help loads extensions and reports a failed one on stderr. The wrapper
# runs subcommands bare, so a new upstream subcommand must reach its
# bare_subcommands.
docker run --rm -v "${PW_CACHE_MOUNT}" "${IMAGE}" bash -c '
grep -q "TOOLBOX_HOST_WORKSPACE" /etc/claude-code/CLAUDE.md \
    || { echo "FAILED: /etc/claude-code/CLAUDE.md missing the agent instructions"; exit 1; }
cd /tmp
codex_prompt=$(codex debug prompt-input 2>&1)
printf "%s\n" "$codex_prompt" | grep -q "TOOLBOX_HOST_WORKSPACE" \
    || { echo "FAILED: codex prompt missing the agent instructions:"; printf "%s\n" "$codex_prompt" | tail -5; exit 1; }
grep -qF -- "-e /usr/local/lib/toolbox/pi/agent-instructions.ts" /usr/local/bin/pi \
    || { echo "FAILED: /usr/local/bin/pi is not the agent-instructions wrapper"; exit 1; }
if pi --help 2>&1 >/dev/null | grep -q "Failed to load extension"; then
    echo "FAILED: pi cannot load the agent-instructions extension"; exit 1
fi
help_subcmds=$(pi --help 2>/dev/null | sed -n "s/^  pi \([a-z]*\) .*/\1/p" | sort -u | tr "\n" " ")
wrapper_subcmds=$(sed -n "s/^bare_subcommands=\"\(.*\)\"$/\1/p" /usr/local/bin/pi | tr " " "\n" | sort -u | tr "\n" " ")
[ -n "$wrapper_subcmds" ] && [ "$help_subcmds" = "$wrapper_subcmds" ] \
    || { echo "FAILED: pi --help lists [${help_subcmds}], bin/pi bare_subcommands is [${wrapper_subcmds}]"; exit 1; }
echo "OK: agent instructions reach Claude Code, Codex and pi"
'

echo ""
echo "=== Codex system hooks (Image Default) ==="
# Codex runs /etc/codex/hooks.json with no per-user trust step; a hook in
# ~/.codex/hooks.json waits for the developer to trust it by hand. The same
# check the build stage runs on the file it writes, here on the one the image
# ships, as a non-root UID: each image hook on its own event.
docker run --rm -v "${PW_CACHE_MOUNT}" "${IMAGE}" bash -c '
/usr/local/lib/toolbox/codex-hooks-check.sh /etc/codex/hooks.json \
    || { echo "FAILED: /etc/codex/hooks.json does not carry the image hooks"; exit 1; }
echo "OK: codex system hooks baked"
'

echo ""
echo "=== Worktrunk system config (Image Default) ==="
# wt reads /etc/xdg/worktrunk/config.toml below the user config; a moved path
# leaves every developer without the worktree hooks, silently.
docker run --rm -v "${PW_CACHE_MOUNT}" "${IMAGE}" bash -c '
shown=$(wt config show 2>&1)
printf "%s\n" "$shown" | grep -q "SYSTEM CONFIG @ /etc/xdg/worktrunk/config.toml" \
    || { echo "FAILED: wt does not load the system config"; exit 1; }
printf "%s\n" "$shown" | grep -q "prune = \"wt step prune\"" \
    || { echo "FAILED: worktrunk system config missing the post-start hooks"; exit 1; }
echo "OK: worktrunk system config baked"
'

echo ""
echo "=== SSH host-key trust (git-over-ssh, issue #366) ==="
# The baked /etc/ssh/ssh_config.d/10-toolbox.conf must make `ssh -G` report
# StrictHostKeyChecking=accept-new (no first-contact prompt, still rejects
# CHANGED keys) and point UserKnownHostsFile at the writable, persistent state
# mount. A dropped COPY or a base image without the ssh_config.d Include fails
# here.
docker run --rm -v "${PW_CACHE_MOUNT}" "${IMAGE}" bash -c '
set -e
cfg=$(ssh -G github.com)
echo "$cfg" | grep -qx "stricthostkeychecking accept-new" \
    || { echo "FAILED: StrictHostKeyChecking not accept-new (ssh_config.d drop-in not loaded?)"; exit 1; }
echo "$cfg" | grep -qiE "^userknownhostsfile .*toolbox-state" \
    || { echo "FAILED: UserKnownHostsFile not on the state mount"; exit 1; }
echo "OK: ssh accept-new + known_hosts on state mount"
'

echo ""
echo "=== init.d bijection + executability ==="
# Shell-side counterpart of TestCatalogInitDBijection: confirms the
# Dockerfile COPY → in-image direction restored exec bits despite embed.FS
# stripping them.
docker run --rm -v "${PW_CACHE_MOUNT}" "${IMAGE}" bash -c '
set -e
INIT_D=/usr/local/lib/toolbox/init.d
if [ ! -d "$INIT_D" ]; then
    echo "FAILED: $INIT_D missing inside image"
    exit 1
fi
fail=0
count=0
for f in "$INIT_D"/*.sh; do
    if [ ! -x "$f" ]; then
        echo "FAILED: $f is not executable (mode 0755 required)"
        fail=1
    fi
    count=$((count+1))
done
if [ "$count" -ne 19 ]; then
    echo "FAILED: $count init.d/*.sh found, expected exactly 19 (12 catalog InitScripts + 7 system)"
    fail=1
fi
if [ "$fail" -eq 0 ]; then
    echo "OK: $count init.d scripts present and executable"
fi
exit $fail
'

echo ""
echo "=== managed statusline baked ==="
# 35-statusline.sh force-points settings.json at this baked script every boot;
# assert it shipped and parses (a syntax error would break every prompt render).
docker run --rm -v "${PW_CACHE_MOUNT}" "${IMAGE}" bash -c '
set -e
SL=/etc/toolbox/statusline-command.sh
[ -f "$SL" ] || { echo "FAILED: $SL missing inside image"; exit 1; }
bash -n "$SL" || { echo "FAILED: $SL has a syntax error"; exit 1; }

# Render it. bash -n proves the file parses and nothing more, which is not
# enough for a line built from Private Use Area glyphs and date arithmetic:
# both survive a syntax check intact while rendering wrongly. Why the glyphs
# are byte escapes: .claude/rules/image-build.md.
now=$(date +%s)
make_json() {  # make_json <cwd> — one fixture shape, pointed wherever the caller needs
  j="{\"cwd\":\"$1\",\"session_id\":\"smoke\",\"model\":{\"display_name\":\"M\"},"
  j="$j\"effort\":{\"level\":\"xhigh\"},"
  j="$j\"permission_mode\":\"acceptEdits\",\"pr\":{\"number\":4321,\"review_state\":\"pending\"},"
  j="$j\"workspace\":{\"repo\":{\"name\":\"sentinel-reponame\"},\"git_worktree\":\"sentinel-wt\"},"
  j="$j\"context_window\":{\"used_percentage\":37,\"context_window_size\":1000000},"
  j="$j\"prompt_cache\":{\"warm\":false,\"caching_observed\":true},"
  j="$j\"rate_limits\":{"
  j="$j\"five_hour\":{\"used_percentage\":42,\"resets_at\":$((now + 9030))},"
  j="$j\"seven_day\":{\"used_percentage\":61,\"resets_at\":$((now + 230000))},"
  j="$j\"spend_limit\":{\"used_percentage\":137,\"resets_at\":$((now + 900000))}}}"
  printf "%s" "$j"
}
json=$(make_json /tmp/sentinel-cwd)

# Strip the colour escapes. One of them sits between the percentage and the
# window name, so every pattern below would otherwise have to know the palette.
strip_ansi() { sed "s/\x1b\[[0-9;]*m//g"; }
out=$(printf "%s" "$json" | bash "$SL" | strip_ansi)

# Every glyph below is explicit UTF-8 bytes, for the reasons in
# .claude/rules/image-build.md, plus one local to a test: a literal character
# here is blanked in step with the bug it guards, so the pattern then matches
# anything. Assert each is non-empty or none of them proves a thing.
# Built with printf, never with a dollar-quoted string, whose quotes would end
# the single-quoted body (see the note after the first body).
printf -v reset_icon "\xef\x80\xa1"   # nf-fa-refresh U+F021, precedes every countdown
printf -v cold_icon  "\xe2\x9d\x84"   # snowflake U+2744, cold prompt cache
printf -v git_icon   "\xee\x9c\xa5"   # nf-dev-git_branch U+E725, precedes the branch
printf -v model_icon "\xef\x84\xb5"   # nf-fa-rocket U+F135, precedes the model name
printf -v eff_icon   "\xef\x83\xa7"   # nf-fa-bolt U+F0E7, precedes the effort level
printf -v wt_icon    "\xef\x84\xa6"   # nf-fa-code_fork U+F126, marks a linked worktree
printf -v clock_icon "\xef\x80\x97"   # nf-fa-clock_o U+F017, the retired duration segment
printf -v bar_full   "\xe2\x96\x88"   # U+2588, a used fifth of the context bar
printf -v bar_empty  "\xe2\x96\x91"   # U+2591, a free one
# The icons are asserted one by one rather than as a set: the failure this
# guards emptied every assignment at once, but the bar, being non-PUA,
# survived it, so a pattern that covers only some of them is how the next
# one ships.
for _g in "$reset_icon" "$cold_icon" "$git_icon" "$model_icon" "$eff_icon" \
          "$wt_icon" "$clock_icon" "$bar_full" "$bar_empty"; do
  [ -n "$_g" ] || { echo "FAILED: a glyph in this test is empty; the assertions below would prove nothing"; exit 1; }
done

# Countdowns, never the wall-clock date they replaced. The icon is part of each
# pattern, so an emptied glyph cannot slip through, and the deadline is matched
# whole: 230000s is 2d15h and the day branch floors, 9030s is 2h30m30s, the
# half minute absorbing the seconds between this now and the render.
case "$out" in
  *"7d 61% ${reset_icon}2d"*) ;;
  *) echo "FAILED: weekly window is not 7d 61% <icon>2d: $out"; exit 1 ;;
esac
case "$out" in
  *"5h 42% ${reset_icon}2h30m"*) ;;
  *) echo "FAILED: five-hour window did not use the sub-24h hours branch: $out"; exit 1 ;;
esac

# The spend limit is the third window and the only one that reports past 100.
# The colour is clamped there, never the number, so 137 must survive verbatim.
case "$out" in
  *"\$ 137%"*) ;;
  *) echo "FAILED: spend limit missing or its number clamped: $out"; exit 1 ;;
esac

# Cold prompt cache. warm is false in the fixture, and the jq alternative
# operator treats false as empty: read that field with // "" and this glyph
# silently stops rendering for good.
case "$out" in
  *"$cold_icon"*) ;;
  *) echo "FAILED: cold prompt cache glyph missing: $out"; exit 1 ;;
esac

# The context bar names its window only when it is not the default one. The
# percentage here differs from every rate-limit percentage on purpose, so a bug
# that renders the wrong one cannot land on a matching number. The bar itself is
# part of the pattern: 37% fills two fifths, and nothing else on the line would
# report a blanked bar.
case "$out" in
  *"${bar_full}${bar_full}${bar_empty}${bar_empty}${bar_empty} 37% 1M"*) ;;
  *) echo "FAILED: context bar, its fill or its window name are wrong: $out"; exit 1 ;;
esac

# The model segment, for its two icons. Nothing else asserts either, and the
# failure these escapes exist for took out every icon in the file at once.
case "$out" in
  *"${model_icon} M "*) ;;
  *) echo "FAILED: model segment missing or its icon blank: $out"; exit 1 ;;
esac
case "$out" in
  *"${eff_icon}xhigh"*) ;;
  *) echo "FAILED: effort segment missing, its icon blank, or not the level the JSON sent: $out"; exit 1 ;;
esac
# Claude Code omits effort on a model that does not take the parameter, so an
# absent field means no effort to show, never a default from settings.json.
out_noeff=$(printf "%s" "$json" | jq -c "del(.effort)" | bash "$SL" | strip_ansi)
case "$out_noeff" in
  *"$eff_icon"*) echo "FAILED: effort rendered for a model whose JSON carries none: $out_noeff"; exit 1 ;;
esac

# Four fields the fixture supplies are deliberately unrendered, each because
# another surface carries it at the same moment: the open PR and the permission
# mode (the Claude Code hint line, one row below), the repository name (the
# herdr workspace label) and the working directory (the starship prompt). The
# fixture carries all four, so every absence below was actually exercised. The
# session duration is asserted with them but belongs to no such pair: it was
# dropped because nobody acted on it, and it would come back just as silently.
case "$out" in
  *sentinel-cwd*) echo "FAILED: the working directory is being rendered again: $out"; exit 1 ;;
esac
case "$out" in
  *sentinel-reponame*) echo "FAILED: the repository name is rendered here as well as in the herdr sidebar: $out"; exit 1 ;;
esac
case "$out" in
  *4321*) echo "FAILED: the PR number is rendered here as well as on the hint line: $out"; exit 1 ;;
esac
case "$out" in
  *ACCEPT*) echo "FAILED: the permission mode is rendered here as well as on the hint line: $out"; exit 1 ;;
esac
case "$out" in
  *"$clock_icon"*) echo "FAILED: the session duration segment is back: $out"; exit 1 ;;
esac

# Render once more under the C locale, the configuration that caught this. The
# icons were \u escapes once and broke exactly here: bash converts those through
# LC_CTYPE and emits the escape as text under a C locale, and the script cannot
# fix it from the inside because LC_ALL outranks whatever it exports. LANG is
# overridable by a user env passthrough, so this is reachable, not theoretical.
out_c=$(printf "%s" "$json" | LC_ALL=C bash "$SL" | strip_ansi)
for _g in "$reset_icon" "$cold_icon" "$model_icon" "$eff_icon" "$bar_full" "$bar_empty"; do
  case "$out_c" in
    *"$_g"*) ;;
    *) echo "FAILED: a glyph does not survive LC_ALL=C; the escapes leaked as text: $out_c"; exit 1 ;;
  esac
done

# The branch is the one thing kept for failing the same test the four absences
# above pass, and an exception nobody tests is an exception that quietly stops
# existing. The fixture above cannot carry it: its cwd is not a repository, so
# the whole git segment is empty and every assertion on it would be vacuous.
repo=/tmp/sentinel-workdir
mkdir -p "$repo"
git init -q -b sentinel-branch "$repo" >/dev/null 2>&1 \
  || { echo "FAILED: cannot create the fixture repository"; exit 1; }
out_git=$(printf "%s" "$(make_json "$repo")" | bash "$SL" | strip_ansi)
case "$out_git" in
  *"${git_icon} sentinel-branch"*) ;;
  *) echo "FAILED: the branch is gone from the git segment: $out_git" ; exit 1 ;;
esac
case "$out_git" in
  *"${wt_icon} sentinel-wt"*) ;;
  *) echo "FAILED: the linked-worktree marker or its name is missing: $out_git"; exit 1 ;;
esac

# Mode badges come from the plugin version Claude Code has installed, never
# from a cache glob: the cache keeps superseded versions beside the live one,
# and the glob takes 5.3.10 over 5.3.9 by spelling alone. The user install
# below is the one the glob skips; the project install sits second in its array
# and must still win inside its project, as Claude Code itself resolves it.
# A namesake from another marketplace, listed first, must never answer.
cfg=/tmp/sentinel-claude
for v in 5.3.9 5.3.10; do
  mkdir -p "$cfg/plugins/cache/ponytail/ponytail/$v/hooks"
  printf "echo badge-%s\n" "$v" > "$cfg/plugins/cache/ponytail/ponytail/$v/hooks/ponytail-statusline.sh"
done
proj=/tmp/sentinel-proj
mkdir -p "$proj/sub"
jq -n --arg c "$cfg/plugins/cache/ponytail/ponytail" --arg proj "$proj" \
  "{version: 2, plugins: {\"ponytail@elsewhere\": [{scope: \"user\", installPath: (\$c + \"/5.3.10\")}],
    \"ponytail@ponytail\": [
     {scope: \"user\", installPath: (\$c + \"/5.3.9\")},
     {scope: \"project\", projectPath: \$proj, installPath: (\$c + \"/5.3.10\")}]}}" \
  > "$cfg/plugins/installed_plugins.json"
out_badge=$(printf "%s" "$json" | CLAUDE_CONFIG_DIR=$cfg bash "$SL" | strip_ansi)
case "$out_badge" in
  *badge-5.3.10*|*"badge-5.3.9"*badge-5.3.9*) echo "FAILED: mode badge not the installed version, or rendered twice: $out_badge"; exit 1 ;;
  *badge-5.3.9*) ;;
  *) echo "FAILED: mode badge missing for an installed plugin: $out_badge"; exit 1 ;;
esac
out_badge=$(printf "%s" "$(make_json "$proj/sub")" | CLAUDE_CONFIG_DIR=$cfg bash "$SL" | strip_ansi)
case "$out_badge" in
  *badge-5.3.10*) ;;
  *) echo "FAILED: a project install does not win inside its project: $out_badge"; exit 1 ;;
esac
rm "$cfg/plugins/installed_plugins.json"
out_badge=$(printf "%s" "$json" | CLAUDE_CONFIG_DIR=$cfg bash "$SL" | strip_ansi)
case "$out_badge" in
  *badge-*) echo "FAILED: a badge rendered with no install record to resolve it: $out_badge"; exit 1 ;;
esac

echo "OK: managed statusline present, parses and renders"
'

echo ""
echo "=== baked starship symbols ==="
# Same failure as the statusline icons, and this file already lost one to it:
# git_branch shipped as a bare space. The symbols are TOML escapes now, so this
# asserts the parsed values still hold a glyph rather than whitespace.
docker run --rm -v "${PW_CACHE_MOUNT}" "${IMAGE}" python3 -c '
import tomllib, sys
cfg = tomllib.load(open("/etc/toolbox/starship.toml", "rb"))
bad = []
for section in ("git_branch", "kubernetes", "terraform", "gcloud", "docker_context"):
    sym = cfg.get(section, {}).get("symbol", "")
    if not any(ord(c) > 127 for c in sym):
        bad.append(f"{section}={sym!r}")
if bad:
    print("FAILED: starship symbols carry no glyph: " + ", ".join(bad))
    sys.exit(1)
print("OK: starship symbols survive as glyphs")
'

echo ""
echo "=== toolbox-refresh graphify (real installer) ==="
# Runtime half of TestToolboxRefreshRunsTheRepoInstallersFromTheRepoRoot, which
# drives fake installers. Run `toolbox-refresh graphify` from a subdirectory of
# a throwaway repo that has opted in (graphify-out/ present) and read the result
# back out of the files it actually wrote: the PreToolUse matchers must be the
# narrowed values, no wide upstream matcher may survive `graphify install`, and
# the .graphify-bak must be gone.
#
# The seed carries the wide upstream matchers plus one hand-edited matcher the
# normalisation must NOT touch — that "only the known upstream values" clause is
# what stops the refresh from stomping a user's own hook, and a jq expression
# widened by accident would still pass every other assertion here.
#
# The graphify-owned-pair assertions require `graphify install` to have
# succeeded, which is the point — a refresh that cannot install has nothing to
# duplicate either.
docker run --rm -v "${PW_CACHE_MOUNT}" "${IMAGE}" bash -c '
set -e
command -v graphify >/dev/null 2>&1 || { echo "SKIP: graphify not installed"; exit 0; }
command -v claude >/dev/null 2>&1 || { echo "SKIP: claude not installed"; exit 0; }
mkdir -p "$HOME/.claude"
# pi refreshes into .pi/skills, and its gate is the ~/.pi bind mount — absent
# in a throwaway container, so the pass would be skipped and its half of this
# block would prove nothing. Create it here: that
# is the one condition a real session always has and this one never does.
mkdir -p "$HOME/.pi"
d=$(mktemp -d)
cd "$d"
git init -q
mkdir -p graphify-out .claude sub
printf "%s" "{\"hooks\":{\"PreToolUse\":[{\"matcher\":\"Bash|Grep\",\"hooks\":[]},{\"matcher\":\"Read|Glob\",\"hooks\":[]},{\"matcher\":\"Write|Edit\",\"hooks\":[]}]}}" > .claude/settings.json
# Snapshot retention: 12 dated dirs in, 10 out, oldest dropped. Seed distinct
# mtimes because the prune orders by mtime — graphify appends _2, _3 … to
# same-day runs and those do not sort lexically past _10. keeper/ is the control
# for the pattern being anchored: an undated sibling must never be swept.
for i in 01 02 03 04 05 06 07 08 09 10 11 12; do mkdir -p "graphify-out/2026-03-$i"; touch -d "2026-03-$i" "graphify-out/2026-03-$i"; done
mkdir -p graphify-out/keeper
(cd sub && toolbox-refresh graphify >/dev/null 2>&1) || { echo "FAILED: toolbox-refresh graphify exited non-zero"; exit 1; }
# Exactly one graphify-owned hook per narrowed matcher, whatever else the file
# carries. Counting matchers alone cannot say this: the seed entries end up at
# Grep and Glob too, and they are supposed to. Ownership is the same test
# upstream uses on its own hooks (install.py:1768) — the entry mentions
# graphify — which is precisely the half of that test the rename leaves intact.
assert_gfy_pair() {
    n=$(jq "[.hooks.PreToolUse[] | select((.matcher == \"Grep\" or .matcher == \"Glob\") and (tostring | contains(\"graphify\")))] | length" .claude/settings.json)
    [ "$n" = "2" ] || { echo "FAILED: ${1}: ${n} graphify-owned narrowed hook entr(ies), expected exactly 2 (one Grep, one Glob)"; exit 1; }
}
assert_narrowed() {
    wide=$(jq "[.hooks.PreToolUse[].matcher | select(. == \"Bash|Grep\" or . == \"Read|Glob\")] | length" .claude/settings.json)
    [ "$wide" = "0" ] || { echo "FAILED: ${1}: ${wide} wide PreToolUse matcher(s) survived normalisation"; exit 1; }
    narrow=$(jq "[.hooks.PreToolUse[].matcher | select(. == \"Grep\" or . == \"Glob\")] | length" .claude/settings.json)
    [ "$narrow" -ge 2 ] || { echo "FAILED: ${1}: only ${narrow} narrowed matcher(s), expected Grep and Glob"; exit 1; }
    kept=$(jq "[.hooks.PreToolUse[].matcher | select(. == \"Write|Edit\")] | length" .claude/settings.json)
    [ "$kept" = "1" ] || { echo "FAILED: ${1}: the hand-edited Write|Edit matcher did not survive normalisation"; exit 1; }
    assert_gfy_pair "$1"
}
assert_narrowed "first refresh"
snaps=$(find graphify-out -maxdepth 1 -type d -name "20*" | wc -l)
[ "$snaps" = "10" ] || { echo "FAILED: ${snaps} dated graphify-out snapshots after the prune, expected 10"; exit 1; }
[ ! -d graphify-out/2026-03-02 ] || { echo "FAILED: the prune kept the oldest snapshots instead of the newest"; exit 1; }
[ -d graphify-out/2026-03-12 ] || { echo "FAILED: the prune removed the newest snapshot"; exit 1; }
[ -d graphify-out/keeper ] || { echo "FAILED: the prune swept an undated graphify-out directory"; exit 1; }
[ ! -e .claude/settings.json.graphify-bak ] || { echo "FAILED: settings.json.graphify-bak left in the workspace"; exit 1; }
# The pi pass, under the root pi reads. Name where graphify did write: an upstream move of the pi root then reads off
# the CI log instead of looking like a failed install.
[ -f .pi/skills/graphify/SKILL.md ] || { echo "FAILED: the pi pass did not install .pi/skills/graphify/SKILL.md (graphify wrote: $(find . -path "*graphify/SKILL.md" ! -path "./.claude/*" | tr "\n" " "))"; exit 1; }
# Second refresh, the case the normalisation itself creates: graphify install
# recognises its own hooks by (wide upstream matcher) AND (entry mentions
# graphify), so once we have narrowed the matcher it no longer sees its own work
# and appends a fresh pair on every refresh.
rm -f .claude/skills/graphify/SKILL.md
toolbox-refresh graphify >/dev/null 2>&1 || { echo "FAILED: toolbox-refresh graphify exited non-zero on the second refresh"; exit 1; }
# The refresh must have actually re-installed, or the assertions below would
# pass by installing nothing at all: nothing appended, no duplicate possible.
[ -f .claude/skills/graphify/SKILL.md ] || { echo "FAILED: the second refresh did not re-install the graphify skill — the assertions below would prove nothing"; exit 1; }
assert_narrowed "second refresh"
# Compare whole entries, not their serialisations: object key order is not
# significant in JSON, and a tostring-based check would call two equivalent
# entries distinct — weaker than the jq in toolbox-refresh, which is the thing
# under test here.
dupe_count=$(jq "(.hooks.PreToolUse | length) - (.hooks.PreToolUse | unique | length)" .claude/settings.json)
[ "$dupe_count" = "0" ] || { echo "FAILED: ${dupe_count} duplicate PreToolUse entr(ies) after a second refresh"; exit 1; }
# Third refresh, the case a verbatim dedup could never have caught: a graphify
# upgrade that changes the hook payload. The stale narrowed entry and the freshly
# appended one now differ, so nothing collapses them by equality — only dropping
# by ownership does. Mutating the command here is exactly what an upstream bump
# does to it (install.py appends --strict this way).
jq "(.hooks.PreToolUse[] | select(.matcher == \"Grep\") | .hooks[]?.command) |= . + \" --stale-payload\"" .claude/settings.json > settings.next
mv settings.next .claude/settings.json
rm -f .claude/skills/graphify/SKILL.md
toolbox-refresh graphify >/dev/null 2>&1 || { echo "FAILED: toolbox-refresh graphify exited non-zero on the third refresh"; exit 1; }
[ -f .claude/skills/graphify/SKILL.md ] || { echo "FAILED: the third refresh did not re-install the graphify skill"; exit 1; }
assert_narrowed "third refresh, changed payload"
stale=$(jq "[.hooks.PreToolUse[] | select(tostring | contains(\"--stale-payload\"))] | length" .claude/settings.json)
[ "$stale" = "0" ] || { echo "FAILED: ${stale} stale-payload PreToolUse entr(ies) survived the refresh that replaced them"; exit 1; }
echo "OK: matchers narrowed, hand-edited matcher kept, no .graphify-bak, one graphify pair across re-refresh and payload change, pi copy installed"
'

echo "=== graphify tracked git hooks (toolbox-refresh, real installer) ==="
bash "$(dirname "${BASH_SOURCE[0]}")/../../../.github/scripts/test-graphify-hooks.sh" "${IMAGE}"

echo "=== npm-global shadow heal (15-npm-shadow-dedupe.sh, real roots) ==="
# Runtime half of the npm_shadow_dedupe tests, which drive the script with
# fixture roots. Here it runs with NO arguments, against the real
# ~/.npm-global and the real /usr/local/lib/node_modules, through the real npm
# — the production path, which no unit test can reach.
#
# Four fixtures, one per branch of the decision. The container is throwaway and
# its npm-global is empty, so nothing else is in scope.
docker run --rm -v "${PW_CACHE_MOUNT}" "${IMAGE}" bash -c '
set -e
seed_volume() {
    mkdir -p "$HOME/.npm-global/lib/node_modules/$1" "$HOME/.npm-global/bin"
    printf "{\"name\":\"%s\",\"version\":\"%s\",\"bin\":{\"%s\":\"cli.js\"}}" "$1" "$2" "$1" > "$HOME/.npm-global/lib/node_modules/$1/package.json"
    printf "#!/usr/bin/env node\n" > "$HOME/.npm-global/lib/node_modules/$1/cli.js"
    ln -sf "../lib/node_modules/$1/cli.js" "$HOME/.npm-global/bin/$1"
}
seed_hoisted() {
    mkdir -p "$HOME/.npm-global/lib/node_modules/$1"
    printf "{\"name\":\"%s\",\"version\":\"%s\"}" "$1" "$2" > "$HOME/.npm-global/lib/node_modules/$1/package.json"
}
seed_baked() {
    sudo mkdir -p "/usr/local/lib/node_modules/$1"
    printf "{\"name\":\"%s\",\"version\":\"%s\"}" "$1" "$2" | sudo tee "/usr/local/lib/node_modules/$1/package.json" >/dev/null
}
# Stale: the image moved past the volume copy. Goes, link and all.
seed_volume smoke-stale 1.0.0;        seed_baked smoke-stale 2.0.0
# Ahead of the image, the self-update case. Stays.
seed_volume smoke-ahead 3.0.0;        seed_baked smoke-ahead 2.0.0
# Prerelease of the version the image ships: older, whatever sort -V thinks.
seed_volume smoke-pre 2.0.0-beta.1;   seed_baked smoke-pre 2.0.0
# Hoisted dependency: no bin link, so not ours to remove even though it is stale.
seed_hoisted smoke-dep 1.0.0;         seed_baked smoke-dep 9.0.0
/usr/local/lib/toolbox/init.d/15-npm-shadow-dedupe.sh || { echo "FAILED: 15-npm-shadow-dedupe.sh exited non-zero"; exit 1; }
[ ! -d "$HOME/.npm-global/lib/node_modules/smoke-stale" ] || { echo "FAILED: the stale shadow survived"; exit 1; }
[ ! -e "$HOME/.npm-global/bin/smoke-stale" ] || { echo "FAILED: the stale bin symlink outlived its package — PATH now resolves to nothing"; exit 1; }
[ -d "$HOME/.npm-global/lib/node_modules/smoke-ahead" ] || { echo "FAILED: a volume copy newer than the image was removed — a self-update would be rolled back on every shell"; exit 1; }
[ ! -d "$HOME/.npm-global/lib/node_modules/smoke-pre" ] || { echo "FAILED: a prerelease older than the baked release survived"; exit 1; }
[ -d "$HOME/.npm-global/lib/node_modules/smoke-dep" ] || { echo "FAILED: a hoisted dependency was removed — its dependent resolves it from there"; exit 1; }
echo "OK: stale shadow and its bin link removed, prerelease ranked below its release, self-update and hoisted dependency untouched"
'

echo "=== toolbox-refresh playwright-cli (agents pass, real installer) ==="
# codex and pi read .agents/skills, which the claude install never writes, so
# the agents pass is the only thing that puts the skill where they look. Run the
# real command in a throwaway repo opted in the way a user opts in.
docker run --rm -v "${PW_CACHE_MOUNT}" "${IMAGE}" bash -c '
set -e
command -v playwright-cli >/dev/null 2>&1 || { echo "SKIP: playwright-cli not installed"; exit 0; }
command -v claude >/dev/null 2>&1 || { echo "SKIP: claude not installed"; exit 0; }
mkdir -p "$HOME/.claude"
d=$(mktemp -d)
cd "$d"
git init -q
mkdir -p .claude/skills/playwright-cli
toolbox-refresh playwright-cli >/dev/null 2>&1 || { echo "FAILED: toolbox-refresh playwright-cli exited non-zero"; exit 1; }
[ -f .claude/skills/playwright-cli/SKILL.md ] || { echo "FAILED: the claude pass did not install .claude/skills/playwright-cli/SKILL.md"; exit 1; }
[ -f .agents/skills/playwright-cli/SKILL.md ] || { echo "FAILED: the agents pass did not install .agents/skills/playwright-cli/SKILL.md — codex and pi read nothing else"; exit 1; }
echo "OK: both playwright-cli skill roots installed"
'

echo "=== Global skills (real boot: no rewrite, self-heal) ==="
# Runtime half of TestSyncSkill*: the init.d members that install the baked
# global skills, run twice. The second start must write no SKILL.md, and a
# deleted skill must come back at the next one.
docker run --rm -v "${PW_CACHE_MOUNT}" "${IMAGE}" bash -c '
set -e
command -v claude >/dev/null 2>&1 || { echo "SKIP: claude not installed"; exit 0; }
mkdir -p "$HOME/.claude"
# Every init.d member that syncs a skill, and every skill the image baked.
members=$(grep -l toolbox_sync_skill /usr/local/lib/toolbox/init.d/*.sh)
skills=$(ls /usr/local/share/toolbox/skills)
[ -n "$members" ] && [ -n "$skills" ] || { echo "FAILED: no skill-syncing init.d member or no baked skill"; exit 1; }
boot() { for s in $members; do "$s" >/dev/null 2>&1 || { echo "FAILED: $s exited non-zero"; exit 1; }; done; }
boot
for root in "$HOME/.claude/skills" "$HOME/.agents/skills"; do
    for skill in $skills; do
        cmp -s "/usr/local/share/toolbox/skills/$skill/SKILL.md" "$root/$skill/SKILL.md" || { echo "FAILED: $root/$skill/SKILL.md is not the baked copy"; exit 1; }
    done
done
find "$HOME/.claude/skills" "$HOME/.agents/skills" -name SKILL.md -exec touch -d @1 {} +
boot
changed=$(find "$HOME/.claude/skills" "$HOME/.agents/skills" -name SKILL.md -newermt @1 | tr "\n" " ")
[ -z "$changed" ] || { echo "FAILED: a second start rewrote $changed"; exit 1; }
rm -rf "$HOME/.claude/skills/gh" "$HOME/.agents/skills/herdr"
boot
[ -s "$HOME/.claude/skills/gh/SKILL.md" ] && [ -s "$HOME/.agents/skills/herdr/SKILL.md" ] || { echo "FAILED: a deleted global skill did not come back at the next start"; exit 1; }
echo "OK: global skills installed from the baked copies, untouched on a second start, restored after a delete"
'
}

main "$@"; exit
