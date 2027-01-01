# A running Herdr Core Shell is refreshed on offer, not automatically

Status: accepted, amended below and by
[ADR 0029](0029-the-bridge-daemon-announces-a-newer-image.md), not yet built,
which takes up the bridge daemon poller as an announcement only

The [Herdr Core Shell](../../CONTEXT.md#herdr-core-shell) is a
[Detached Shell](../../CONTEXT.md#detached-shell): `toolbox herdr` creates it
and exits, so no host process attaches to it, no
[Image Prefetch](../../CONTEXT.md#image-prefetch) polls behind it, and the
[Idle Reload](../../CONTEXT.md#idle-reload), a `precmd` trigger in an attached
shell, cannot reach it. A Shell left up for days stayed on its image until a
`toolbox herdr stop`.

The decision: a `toolbox herdr` that joins a running Shell whose image is
behind (the local store newer than the container, or the registry newer than
the store) lists what the recreate would end and asks. That is the
[Detached Shell Refresh](../../CONTEXT.md#detached-shell-refresh). The default
answer is yes when the Shell is quiescent, that is nothing outside its baseline
would end, and no otherwise. The replacement goes through the create path, so
the machine is updated and `hc` installed again. This narrows, for this Shell
only, the [Start-up Refresh Prompt](../../CONTEXT.md#start-up-refresh-prompt)'s
rule that a running container is never asked about
([ADR 0005](0005-prompted-image-refresh-on-shell-start.md),
[ADR 0008](0008-refresh-prompt-on-a-stopped-container.md)): the reason
behind that rule, ending whatever else is attached, is shown to the person
and left to them.

## Considered Options

**Automatic recreate when quiescent.** Rejected: herdr-core keeps agents
alive with nobody attached, and an agent waiting at its prompt is a live
process. A rule strict enough to be safe would almost never fire, and one
that skips idle agents would end sessions nobody chose to end, the
surprise [Session Reload](../../CONTEXT.md#session-reload) was named to avoid.

**A poller in the bridge daemon.** It already runs on the host, but it would
take on destroying containers, which it does not do today. Kept for later, if
the offer turns out to be too rare in practice.

**A watcher inside the container.** It would need the Docker socket.

**Gate on herdr-core's agent state (`hc get`).** It tells an idle agent from
a working one, but the process table (`ContainerTop`) is enough to tell an
empty terminal from an occupied one, and the person decides the rest.

## Consequences

Without a tty there is no probe and no offer, so a `toolbox herdr` run from a
script never recreates. Only `toolbox herdr` offers, not `toolbox herdr shell`,
since only it registers the machine. The Orca Shell had the same gap; the
amendment below closes it.

## Amendment: the Orca Shell is offered too

The [Orca Shell](../../CONTEXT.md#orca-shell) is the other Detached Shell, with
the same gap, and `toolbox orca` now makes the same offer on a running Orca
Shell whose image is behind; `toolbox orca shell` does not, as
`toolbox herdr shell` does not. The decision above carries over unchanged: an
offer, never automatic, its default steered by quiescence. Two choices are
new.

**A baseline per Shell kind.** Quiescence is judged against the baseline of
the kind the plan describes (the Orca Shell's plan names its Orca version,
`SessionPlan.OrcaVersion`), and one kind's processes are never baseline in the other: herdr-core's
processes in an Orca Shell are listed, and so are the Orca server's in a
Herdr Core Shell. The Orca baseline is read off process tables recorded from a
real Orca Shell, idle, with an empty terminal and with an agent at work, kept
as test fixtures: `80-orca.sh` and three `node` processes. Those `node`
processes are matched by the server script each runs, the path after the
server's `orcad/` directory plus a subcommand when one follows, because the
executable is a node runtime whose path carries the server version and a
content hash, and a bare `node` is also what an agent's MCP server or a
script someone started runs. Matching `node` by name would make a busy Shell
quiescent; matching the full path would need a baseline entry per release.
The terminals Orca's daemon opens are shells, judged by their children as
herdr-core's are.

**The pairing wait keys on the log offset and the start line.** The Orca
Shell's server log sits on the state mount and outlives the container, so a
replacement starts with the old server's readiness record in it, and the
teardown appends the old server's stop line. `toolbox orca` notes the log's
size before the session and, when the container it joined was replaced, waits
past that offset; a stop line counts only after a start line past the offset,
so the old server's stop never ends the wait for the new one. A join that kept
its container still reads the log as of the latest start. A replaced Shell
gets no "already running" report, since that report describes the container
that is gone. That report is also what names a requested workspace that
differs from the running Shell's, and the replacement is created on the
requested one, so the offer names the workspace a replacement would run on
when it differs, as it names the server version.

Either key alone falls short. The offset alone lets the old server's stop
line, appended past it by the teardown, read as the new server having
stopped; the start line alone, read from the top, finds the old server's
start and its readiness record until the new server writes its own.

The replacement is planned as a start: it runs the server version this
command resolved, which may differ from the running Orca Shell's (the desktop
app updated itself). The offer names that change above the question. A
different version on an image that is not behind still joins, and changing it
still takes `toolbox orca stop`.
