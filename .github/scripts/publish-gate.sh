#!/usr/bin/env bash
# Decide whether a main push republishes the image: prints publish=true|false
# for $GITHUB_OUTPUT, the reason on stderr. docker-publish.yml fires on go.mod
# because GO_VERSION comes from its toolchain line, yet a require-only bump
# leaves the image as it is and a rebuild would only move :latest's digest.
# Any doubt publishes: a missed publish is silent, an extra one only costs.
# Usage: publish-gate.sh <base> <after>, two commits of the current repo; base
# is the head of the workflow's last successful run (a publish, or a push this
# gate found image-neutral), which docker-publish.yml reads.
set -euo pipefail

base=$1 after=$2
dir=$(dirname "$0")

publish() { echo "publish-gate: $1" >&2; echo "publish=$2"; exit 0; }

git cat-file -e "$base^{commit}" 2>/dev/null || publish "base commit '$base' unusable" true

# The workflow's own push filter, go.mod aside: one list, read where it is kept.
filter=()
while IFS= read -r path; do
  case $path in
    go.mod) ;;
    '!'*) echo "publish-gate: negated push path $path is not supported" >&2; exit 1 ;;
    *) filter+=(":(glob)$path") ;;
  esac
done < <(awk '/^ +paths:$/{p=1; next} p && /^ *#/{next} p && /^ +- /{sub(/^ +- /, ""); gsub(/\047/, ""); print; next} p{exit}' \
  "$dir/../workflows/docker-publish.yml")
[ "${#filter[@]}" -gt 0 ] || { echo "publish-gate: no push paths in docker-publish.yml" >&2; exit 1; }
git diff --quiet --no-renames "$base" "$after" -- "${filter[@]}" || publish "an image input other than go.mod changed" true

go_version_at() { git show "$1:go.mod" 2>/dev/null | "$dir/go-version.sh" - 2>/dev/null; }
old=$(go_version_at "$base") || publish "no GO_VERSION at $base" true
new=$(go_version_at "$after") || publish "no GO_VERSION at $after" true
[ "$old" = "$new" ] || publish "GO_VERSION $old -> $new" true
publish "GO_VERSION stays $new" false
