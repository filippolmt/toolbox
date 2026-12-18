#!/usr/bin/env bash
# Print only the output of the BuildKit step that failed, per job, from a
# failed run's log: `gh run view --log-failed` interleaves every parallel
# step's lines, and the failing one is the `#<n> ERROR` step's own `#<n>` lines.
# Also prints the job's `##[error]` annotations, which name a failure outside
# BuildKit (a gate script, a smoke test). A job with neither (a step that
# failed without logging an ##[error] line) is named on stderr. With a run id,
# exits with gh's status; otherwise 0.
# Usage: ci-failure.sh <run-id>   or   gh run view <id> --log-failed | ci-failure.sh
set -euo pipefail

if [ $# -gt 0 ]; then
  gh run view "$1" --log-failed | "$0"
  exit
fi

# Log line: <job>\t<step>\t<timestamp> <message>. A BuildKit id is unique only
# within one buildx run, so a failed id is keyed by job and step.
awk -F'\t' '
  {
    job = $1
    msg = $0; sub(/^[^\t]*\t[^\t]*\t[^ ]* /, "", msg)
    stepid = $1 SUBSEP $2 SUBSEP substr(msg, 1, index(msg, " "))
    if (!(job in count)) order[++jobs] = job
    count[job]++; text[job, count[job]] = msg; key[job, count[job]] = stepid
    if (msg ~ /^#[0-9]+ ERROR/) failed[stepid] = 1
  }
  END {
    for (j = 1; j <= jobs; j++) {
      job = order[j]; print "== " job; shown = 0
      for (i = 1; i <= count[job]; i++)
        if ((key[job, i] in failed) || text[job, i] ~ /^##\[error\]/) { print text[job, i]; shown++ }
      if (!shown) print job ": no failed BuildKit step or ##[error] line" > "/dev/stderr"
    }
  }
'
