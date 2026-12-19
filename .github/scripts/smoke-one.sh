#!/usr/bin/env bash
# Run one smoke-test.sh check against this container's tools, without an image
# build. The checks sit inside one single-quoted `docker run … bash -c '…'`
# body, so the check_* helpers and the check line are lifted into a body of
# their own, which keeps the '"'"' quoting inside the line working.
# Only a one-line check that calls a top-level helper runs this way; one built
# on a helper defined inside its body, or on the image's own files, needs
# `make test`.
# Usage: smoke-one.sh <check name> [smoke-test.sh path]
set -euo pipefail

name=${1:?usage: smoke-one.sh <check name> [smoke-test.sh path]}
smoke=${2:-internal/build/assets/smoke-test.sh}

helpers=$(sed -n '/^check_[a-z_]*() {/,/^}$/p' "$smoke")
[ -n "$helpers" ] || { echo "smoke-one.sh: no check_* helper in $smoke" >&2; exit 1; }
lines=$(awk -v n="\"$name\"" '/^check_[a-z_]+ / && index($0, n)' "$smoke")
case $(printf '%s' "$lines" | grep -c '^') in
1) ;;
0) echo "smoke-one.sh: no check_* line names \"$name\" in $smoke" >&2; exit 1 ;;
*) printf 'smoke-one.sh: more than one check names "%s":\n%s\n' "$name" "$lines" >&2; exit 1 ;;
esac

body=$(mktemp)
trap 'rm -f "$body"' EXIT
printf "bash -c '\nPASS=0; FAIL=0; SKIP=0\n%s\n%s\n[ \"\$FAIL\" -eq 0 ]\n'\n" "$helpers" "$lines" >"$body"
bash "$body"
