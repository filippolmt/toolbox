#!/usr/bin/env bash
# Print only the output of the BuildKit step that failed, per job, from a
# failed run's log: `gh run view --log-failed` interleaves every parallel
# step's lines, and the failing one is the `#<n> ERROR` step's own `#<n>` lines.
# Also prints the job's `##[error]` annotations, which name a failure outside
# BuildKit (a gate script, a smoke test).
# Usage: ci-build-failure.sh <run-id>   or   gh run view <id> --log-failed | ci-build-failure.sh
set -euo pipefail

if [ $# -gt 0 ]; then
  gh run view "$1" --log-failed | "$0"
  exit
fi

# Log line: <job>\t<step>\t<timestamp> <message>. A BuildKit id is unique only
# within one buildx run, so a failed id is keyed by job and step.
awk -F'\t' '
  {
    job = $1; key = $1 SUBSEP $2
    msg = $0; sub(/^[^\t]*\t[^\t]*\t[^ ]* /, "", msg)
    n[job]++; line[job, n[job]] = msg; lkey[job, n[job]] = key
    if (!(job in seen)) { seen[job] = 1; order[++jobs] = job }
    if (match(msg, /^#[0-9]+ ERROR/)) failed[key, substr(msg, 1, index(msg, " "))] = 1
  }
  END {
    for (j = 1; j <= jobs; j++) {
      job = order[j]; print "== " job
      for (i = 1; i <= n[job]; i++) {
        msg = line[job, i]; id = substr(msg, 1, index(msg, " "))
        if (((lkey[job, i], id) in failed) || msg ~ /^##\[error\]/) print msg
      }
    }
  }
'
