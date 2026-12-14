# Orca Skills live in the Orca Shell, copied from its server

Status: accepted

Orca ships agent skills (`orca-cli`, `orchestration`, `orca-jira`, …) that
teach an agent to drive Orca through its CLI. Nothing installed them in the
[Orca Shell](../../CONTEXT.md#orca-shell), so the agents Orca starts there did
not know how to use Orca.

The decision: at each start the Orca Shell writes the whole bundle its server
names (`orca skills list`), read from that server (`orca skills get`), into a
directory that lives only in the container. Codex and pi read them from the
container-local `~/.agents/skills`; Claude Code reads them because the `claude`
wrapper, in an Orca pane, passes that directory with `--add-dir`. These are the
[Orca Skills](../../CONTEXT.md#orca-skill).

This is the one exception to
[ADR 0020](0020-global-skills-baked-repo-installs-refreshed-on-demand.md),
which bakes a tool's skill at build instead of fetching it: the Orca server is
not in the image. It is downloaded at start at the desktop app's version, and
its skills must match it.

## Considered Options

**Bake the skills in the image, as a Global Skill.** Rejected: the image would
pin one Orca release while the server follows the desktop app, so the skills
would describe another version's CLI.

**Orca's own installer (`orca skills install`).** Rejected: it installs into
`~/.agents/skills` and links each agent's root to it. In toolbox `~/.agents` is
container-local while `~/.claude` is shared by every shell and outlives the
container, so the Claude links would dangle in every other shell and after the
Orca Shell is recreated.

**Copy into the shared Claude skill root, removed on `toolbox orca stop`.**
Rejected: every toolbox shell would see them while Orca runs, and they would
stay behind whenever the Orca Shell ends another way (`toolbox stop --all`, a
Docker restart, a refresh, a start that fails).

## Consequences

- No toolbox shell outside Orca sees an Orca Skill, and nothing is left to
  clean up however the Orca Shell ends.
- A `claude` started from a `toolbox orca shell` terminal, not an Orca pane,
  does not get them: there the `orca` CLI the skills describe is not on `PATH`.
  Codex and pi in that terminal do, since `~/.agents` is the container's.
- `--add-dir` also gives Claude read access to that directory. It is not one of
  the flags `disableSideloadFlags` refuses.
- A sync that fails logs a `warning:` line and the server starts anyway; the
  wrapper adds nothing when the directory is missing.
