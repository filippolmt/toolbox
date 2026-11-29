#!/usr/bin/env bash
set -euo pipefail

# shellcheck source=../bin/agent-topology-lib.sh source-path=SCRIPTDIR
. /usr/local/lib/toolbox/agent-topology-lib.sh

# gh startup integration, gated on `command -v gh` so an INSTALL_GH=false
# image exits silently. Reports credential state, makes gh the Credential
# Owner of its authenticated hosts, and installs gh's official
# agent skill: the copy the Dockerfile baked from the cli/cli tag of the bundled
# gh (toolbox monitoring guidance appended), synced into every active skill
# root only where it differs — no network, no rewrite on every start.
#
# Credential outcomes (decision D-08-creds-tristate):
#   configured        — `gh auth status` exits 0.
#   auth check failed — token stored but verification fails (expired /
#                       revoked / network unreachable on first call).
#                       Detected by: a token IS present (`gh auth token`
#                       succeeds) but `gh auth status` does not — the user
#                       believes they're authenticated and would otherwise
#                       hit an opaque error later in the shell.
#   not configured    — no token at all.
command -v gh >/dev/null 2>&1 || exit 0

if gh auth status >/dev/null 2>&1; then
    echo "  gh: configured"
elif gh auth token >/dev/null 2>&1; then
    echo "  gh: auth check failed (try \`gh auth refresh\` or \`gh auth login\`)"
else
    echo "  gh: not configured"
fi

# Credential Owner (CONTEXT.md): every host gh reports as authenticated — its
# active account answers — gets `gh auth git-credential` as git's helper, so a
# scope added with `gh auth refresh` reaches `git push`, and is recorded as
# owned so the bridge shim stands back for it on get, store and erase. Absolute
# gh path for git under a scrubbed PATH (`brew tap`, see 60-glab.sh). Same
# discipline as 60-glab.sh: system gitconfig only, under the gitconfig lock
# (init.d scripts run in parallel), and the owned-host state is written under
# that same lock, only after the helper landed. Non-fatal: a failed
# registration leaves the host on the bridge.
_gh_bin=$(command -v gh)
_gh_hosts=$(gh auth status --json hosts \
    --jq '.hosts | to_entries[] | select(any(.value[]; .active and .state == "success")) | .key' \
    2>/dev/null) || _gh_hosts=""
for _gh_host in ${_gh_hosts}; do
    sudo flock /tmp/toolbox-gitconfig.lock sh -c '
        git config --system "credential.https://$1.helper" "!$2 auth git-credential" &&
        { grep -qxF -- "$1" "$3" 2>/dev/null || printf "%s\n" "$1" >>"$3"; }
    ' _ "${_gh_host}" "${_gh_bin}" /etc/toolbox/credential-owners ||
        echo "toolbox: gh credential helper for ${_gh_host} failed (non-fatal — ${_gh_host} stays on the git credential bridge)"
done

toolbox_sync_skill gh || true
