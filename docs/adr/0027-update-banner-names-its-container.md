# The update banner names its container

Status: accepted, amended by
[ADR 0029](0029-the-bridge-daemon-announces-a-newer-image.md), not yet
built, which will give the Herdr Core Shell and the Orca Shell a poll. The Orca Shell has had the join-time offer since
[ADR 0026](0026-a-running-herdr-core-shell-is-refreshed-on-offer.md)'s
amendment; where the text below says it has no channel, it predates that

The update banner renders `<state>/update-check`, which the
[Image Prefetch](../../CONTEXT.md#image-prefetch) of an attached
`toolbox shell` writes for as long as that shell is attached. The cache sits
on the state mount every session shares, and its image axis (`image_update`,
`image_state`) is computed against the container of the session that wrote it
last. A [Detached Shell](../../CONTEXT.md#detached-shell) has no prefetch of
its own ([ADR 0026](0026-a-running-herdr-core-shell-is-refreshed-on-offer.md)
names the gap), so its terminals rendered a verdict about another container,
however old: a Shell on the registry's current image announced "a newer
runtime image is downloaded". Two attached sessions on different images hit
the same lie between their own polls.

The decision: the host writes `image_container`, the digest the image verdict
was computed against, on every publish path. The zsh renderer shows the image
axis only when `image_container` equals the container's own
`TOOLBOX_IMAGE_DIGEST` (plain string equality, empty included), and otherwise
treats it as `image_update=0`, `image_state=none`. The rule holds in every
shell, so nothing detects a Detached Shell. A cache without the field comes
from a CLI older than the image and renders as before. The CLI axis is not
about a container and is unchanged.

A Herdr Core Shell's freshness channel stays the join-time offer of
ADR 0026, and the Orca Shell still has none; the banner only stops lying.

## Considered Options

**A poller inside the container.** Rejected: the host is the single
detector, and a second one polling the same registry over another transport
is the split the host-side prefetch removed.

**One `Poll` when `toolbox herdr` joins or creates.** Rejected: it goes stale
on a long-lived Shell, and the Orca Shell's join does no freshness work.

**Discount a cache older than the container.** Rejected: it compares a host
file time against a container start time across the host and VM clocks, and
it misses two attached sessions on different images.

**Detect a Detached Shell per frontend** (`HC_TERMINAL_ID`,
`TOOLBOX_ORCA_VERSION`). Rejected: fragile, and it fixes only one of the two
cases.

## Consequences

A Detached Shell's terminals show no image banner unless the last writer ran
the same image, which is the one case where its verdict is true for them. An
image newer than a running Herdr Core Shell is still announced only by the
join-time offer, and one newer than the Orca Shell not at all. A cache with
no `image_container` field, written by a host CLI that predates it, renders as
before. The first write from a newer CLI stamps the field, even one that
touches only the CLI axis, and leaves it empty when the verdict on disk came
from an older CLI: that verdict is then silent in every shell with a
`TOOLBOX_IMAGE_DIGEST` until the newer CLI publishes the image axis.
