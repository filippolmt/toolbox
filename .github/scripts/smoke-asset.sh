#!/usr/bin/env bash
# Run one zsh smoke check (a function check_zsh reports through _zsh_assert,
# under a literal label: the plugin/<name> loop is out of reach)
# against an image carrying this tree's assets, without the full image build:
# a throwaway overlay over IMAGE gets every single-file COPY of the Dockerfile,
# so an edited zshrc.sh, starship.toml or bin/ script is what the check meets.
# The build context goes through the Docker client, so no bind mount and no
# host path. ZSHRC=<file> layers that file as /etc/zsh/zshrc instead, to watch
# the check go red on a mutated copy. `make test` stays the gate.
# Usage: smoke-asset.sh <check label> <image> [assets dir]
set -euo pipefail

label=${1:?usage: smoke-asset.sh <check label> <image> [assets dir]}
image=${2:?usage: smoke-asset.sh <check label> <image> [assets dir]}
assets=${3:-internal/build/assets}
smoke=$assets/smoke-test.sh

fn=$(awk -v l="\"$label\"" '$1 == "_zsh_assert" && index($0, l " ") { print $NF }' "$smoke")
case $(printf '%s' "$fn" | grep -c '^') in
1) ;;
0) echo "smoke-asset.sh: no _zsh_assert line names \"$label\" in $smoke" >&2; exit 1 ;;
*) printf 'smoke-asset.sh: more than one _zsh_assert names "%s":\n%s\n' "$label" "$fn" >&2; exit 1 ;;
esac
# Every _zsh_* function of check_zsh, so the helpers a check calls (the banner
# seed/render/cleanup) are defined too; then only the named one runs.
# A one-line definition (`name() { …; }`) ends on its own line.
def=$(awk '
    /^    _zsh_[a-z0-9_]*\(\) *\{/ { inside = 1 }
    inside { print }
    inside && (/^    \}/ || /^    _zsh_[a-z0-9_]*\(\) *\{.*\}[[:space:]]*$/) { inside = 0 }
' "$smoke")
grep -q "^    ${fn}() *{" <<<"$def" || { echo "smoke-asset.sh: no definition of $fn in $smoke" >&2; exit 1; }

ctx=$(mktemp -d)
trap 'rm -rf "$ctx"' EXIT
printf 'FROM %s\n' "$image" >"$ctx/Dockerfile"
# Single-file COPYs of the build context: one source, one destination. A
# directory source, a --from stage and a /tmp or /src staging copy stay as the
# image built them.
while read -r chmod src dst; do
    case $dst in */) dst=$dst${src##*/} ;; esac
    file=$assets/$src
    [ "$src" = zshrc.sh ] && [ -n "${ZSHRC:-}" ] && file=$ZSHRC
    mkdir -p "$ctx/assets/$(dirname "$src")"
    cp "$file" "$ctx/assets/$src"
    printf 'COPY %s assets/%s %s\n' "$chmod" "$src" "$dst" >>"$ctx/Dockerfile"
done < <(awk '
    $1 == "COPY" && $2 == "--link" && !/--from/ {
        chmod = "--chmod=0644"; n = 0
        for (i = 3; i <= NF; i++) {
            if ($i ~ /^--chmod=/) { chmod = $i; continue }
            args[++n] = $i
        }
        if (n == 2 && args[1] !~ /\/$/ && args[2] !~ /^\/(tmp|src)\//) print chmod, args[1], args[2]
    }' "$assets/Dockerfile")

# By image ID, untagged: parallel runs from two worktrees cannot swap overlays.
id=$(docker build -q "$ctx")
# A builder that does not load into the local store (buildx docker-container) prints no ID.
[ -n "$id" ] || { echo "smoke-asset.sh: docker build -q printed no image ID: the builder did not load the overlay" >&2; exit 1; }
trap 'rm -rf "$ctx"; docker rmi "$id" >/dev/null 2>&1 || true' EXIT
if docker run --rm "$id" bash -c "$def"$'\n'"$fn"; then
    echo "OK: zsh/$label"
else
    echo "FAILED: zsh/$label"
    exit 1
fi
