# Orca Skills live in the Orca Shell, installed from its server

Status: accepted

Orca ships agent skills that teach an agent to drive Orca through its CLI.
Nothing installed them in the [Orca Shell](../../CONTEXT.md#orca-shell), so the
agents Orca starts there did not know how to use Orca. The decision comes from
[#1745](https://github.com/filippolmt/toolbox/issues/1745) and is built by
[#1746](https://github.com/filippolmt/toolbox/issues/1746) (Codex and pi) and
[#1747](https://github.com/filippolmt/toolbox/issues/1747) (Claude Code).

The decision: at each start, after the server is installed or taken from the
cache and before it is served, the Orca Shell runs the server's own installer
for the whole bundle it ships, with the `universal` target only. That target
writes real copies into the container-local cross-agent root `~/.agents/skills`
and creates no links, so Codex and pi read them there. The Orca Shell then
copies the same skills into a directory of its own in the container's home, not
under any bind mount, laid out as `<dir>/.claude/skills/<name>` and rewritten
whole at each start. In an Orca pane (`ORCA_PANE_KEY` set) the `claude` wrapper
passes `<dir>` with `--add-dir` when `<dir>/.claude/skills` exists. These are the
[Orca Skills](../../CONTEXT.md#orca-skill).

This is the one exception to
[ADR 0020](0020-global-skills-baked-repo-installs-refreshed-on-demand.md),
which bakes a tool's skill at build instead of fetching it: the Orca server is
not in the image. It is downloaded at start at the desktop app's version, or
taken from the cache when offline, and its skills must match the version that
runs.

## Considered Options

**Bake the skills in the image, as a Global Skill.** Rejected: the image would
pin one Orca release while the server follows the desktop app, so the skills
would describe another version's CLI.

**Orca's installer with its default targets.** Rejected: besides
`~/.agents/skills` it links each agent's root to it. In toolbox `~/.agents` is
container-local while `~/.claude` is shared by every shell and outlives the
container, so the Claude links would dangle in every other shell and after the
Orca Shell is recreated. The `universal` target keeps the installer and drops
the links.

**Copy into the shared Claude skill root, removed on `toolbox orca stop`.**
Rejected: every toolbox shell would see them while Orca runs, and they would
stay behind whenever the Orca Shell ends another way (`toolbox stop --all`, a
Docker restart, a refresh, a start that fails).

## Consequences

- No toolbox shell outside the Orca Shell sees an Orca Skill, and nothing is
  left to clean up however the Orca Shell ends. The shared Claude skill root is
  never written.
- A skill a newer bundle drops is gone from the Claude directory at the next
  start, since that directory is rewritten whole.
- A `claude` started from a `toolbox orca shell` terminal, not an Orca pane,
  does not get them: there the `orca` CLI the skills describe is not on `PATH`.
  Codex and pi in that terminal do, since `~/.agents` is the container's.
- `--add-dir` also gives Claude read and edit access to that directory. It is
  not one of the flags `disableSideloadFlags` refuses.
- A failed install or copy prints a `toolbox: orca: warning:` line to the
  server log, which `toolbox orca` relays, and the server starts anyway; the
  wrapper adds nothing when `<dir>/.claude/skills` is missing.
