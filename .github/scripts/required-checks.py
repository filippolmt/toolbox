#!/usr/bin/env python3
"""Check that a job reports every required status check of main on every PR.

A required check no job reports stays pending and blocks every PR, so removing
or renaming a job starts with the ruleset. The ruleset lives on GitHub: this is
a pre-push gate, read through `gh`, not a CI job.
"""
import argparse
import re
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
QUERY = '.[] | select(.type == "required_status_checks") | .parameters.required_status_checks[].context'


def reported_checks(workflow):
    """The check names a workflow's jobs report on every PR: `name:`, else the
    id. A path-filtered workflow reports none: it does not start on every PR.
    shortcut: reads this repo's two-space block style and no reusable-workflow
    job names, upgrade to a YAML parser when a required check needs either."""
    head, _, jobs = workflow.partition("\njobs:\n")
    # Comments and blank lines may sit at any indent inside the block.
    head = re.sub(r"^ *(#.*)?\n", "", head + "\n", flags=re.M)
    trigger = re.search(r"^  pull_request:.*\n(?:   .*\n)*", head, re.M)
    if not trigger or re.search(r"^    paths(-ignore)?:", trigger[0], re.M):
        return []
    names = []
    for job in re.split(r"^(?=  [\w-]+:)", jobs, flags=re.M):
        if key := re.match(r"  ([\w-]+):", job):
            name = re.search(r"^    name: *(.+?) *$", job, re.M)
            names.append(name[1].strip("'\"") if name else key[1])
    return names


def is_reported(context, names):
    # A matrix expression in a job name stands for any text.
    return any(re.fullmatch(".+".join(map(re.escape, re.split(r"\$\{\{.*?\}\}", n))), context) for n in names)


def required_contexts(repo):
    r = subprocess.run(["gh", "api", "repos/{owner}/{repo}/rules/branches/main", "--jq", QUERY],
                       cwd=repo, capture_output=True, text=True)
    if r.returncode != 0:
        sys.stderr.write(f"required-checks: cannot read main's rules: {r.stderr}")
        sys.exit(2)
    return r.stdout


def main():
    ap = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    ap.add_argument("--repo", type=Path, default=ROOT, help="repository whose workflows are read (tests)")
    ap.add_argument("--contexts", choices=["-"], help="'-' reads the required checks from stdin instead of GitHub (tests)")
    args = ap.parse_args()
    contexts = (sys.stdin.read() if args.contexts else required_contexts(args.repo)).splitlines()
    if not contexts:
        print("required-checks: main requires no status check; was the ruleset removed?", file=sys.stderr)
        return 2
    names = [n for f in sorted((args.repo / ".github/workflows").glob("*.yml")) for n in reported_checks(f.read_text())]
    missing = [c for c in contexts if not is_reported(c, names)]
    if missing:
        print(f"required-checks: no job reports {', '.join(missing)} on every PR, so PRs would stay blocked. "
              "Restore the job (without a path filter), or drop the check from main's ruleset before merging.", file=sys.stderr)
        return 1
    print(f"every required check has a job: {', '.join(contexts)}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
