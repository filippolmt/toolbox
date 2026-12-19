#!/usr/bin/env bash
# Decide whether a main push republishes the image: prints publish=true|false
# for $GITHUB_OUTPUT, the reason on stderr. docker-publish.yml fires on go.mod
# because GO_VERSION comes from its toolchain line, yet a require-only bump
# leaves the image as it is and a rebuild would only move :latest's digest.
# Any doubt publishes: a missed publish is silent, an extra one only costs.
# Usage: publish-gate.sh <before> <base> <after>, commits of the current repo:
# the push's before, the head of the workflow's last successful run (a publish,
# or a push this gate found image-neutral), and the push's head. A push that
# touches any other push path publishes unconditionally: an asset rebuild also
# refreshes the base image and apt layers. base decides only a push that
# touched go.mod alone, so a cancelled or failed run's change still counts.
set -euo pipefail

before=$1 base=$2 after=$3
dir=$(dirname "$0")
workflow=${PUBLISH_GATE_WORKFLOW:-$dir/../workflows/docker-publish.yml}

publish() { echo "publish-gate: $1" >&2; echo "publish=$2"; exit 0; }

# The workflow's own push filter, go.mod aside: one list, read where it is kept.
filter=()
while IFS= read -r path; do
  case $path in
    go.mod) ;;
    '!'*) echo "publish-gate: negated push path $path is not supported" >&2; exit 1 ;;
    *) filter+=(":(glob)$path") ;;
  esac
done < <(awk '/^ +paths:$/{p=1; next} p && /^ *#/{next} p && /^ +- /{sub(/^ +- /, ""); gsub(/["\047]/, ""); print; next} p{exit}' "$workflow")
[ "${#filter[@]}" -gt 0 ] || { echo "publish-gate: no push paths in $workflow" >&2; exit 1; }

for commit in "$before" "$base"; do
  git cat-file -e "$commit^{commit}" 2>/dev/null || publish "commit '$commit' unusable" true
done
git diff --quiet --no-renames "$before" "$after" -- "${filter[@]}" || publish "the push touched an image input other than go.mod" true
git diff --quiet --no-renames "$base" "$after" -- "${filter[@]}" || publish "an image input changed since the last successful run" true

go_version_at() { git show "$1:go.mod" 2>/dev/null | "$dir/go-version.sh" - 2>/dev/null; }
old=$(go_version_at "$base") || publish "no GO_VERSION at $base" true
new=$(go_version_at "$after") || publish "no GO_VERSION at $after" true
[ "$old" = "$new" ] || publish "GO_VERSION $old -> $new" true
publish "GO_VERSION stays $new" false
