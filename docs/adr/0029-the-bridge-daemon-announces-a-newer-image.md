# The bridge daemon announces a newer image to Detached Shells

Status: accepted, not yet built. Amends
[ADR 0026](0026-a-running-herdr-core-shell-is-refreshed-on-offer.md) and
[ADR 0027](0027-update-banner-names-its-container.md)

A [Herdr Core Shell](../../CONTEXT.md#herdr-core-shell) or an
[Orca Shell](../../CONTEXT.md#orca-shell) has one dependable way to learn of a
newer image, the [Detached Shell Refresh](../../CONTEXT.md#detached-shell-refresh):
the offer `toolbox herdr` and `toolbox orca` make when run again. Nothing tells
the person when to run them. With no host process attached, no
[Image Prefetch](../../CONTEXT.md#image-prefetch) polls, and the banner stays
silent unless the last verdict was computed for the same image. ADR 0026 kept a
poller in the bridge daemon "for later, if the offer turns out to be too rare
in practice". It did.

The decision: the bridge daemon polls for these two Shells and announces a
newer image with a desktop notification. That is the
[Detached Shell Notice](../../CONTEXT.md#detached-shell-notice). It never
creates, stops or removes a container, which answers ADR 0026's objection: the
replacement stays with the start command and the person who runs it.

- **The poll is the Image Prefetch's own**, download included, under the same
  cadence. It publishes the cache the banner reads, judged against the Shell's
  container, so the banner speaks in these Shells too. A failed download
  sends no notification; the banner reports one that persists, as it does
  today.
- **At most one notification a day per Shell**, for as long as it is behind.
  `:latest` moves with every merge that touches the image, several times a day,
  so one per digest would be noise. The limit survives a daemon restart.
- **The Shell carries what the daemon needs**, recorded as container labels at
  create: the base image reference, the state directory and the command that
  refreshes it, `--profile` included. The daemon plans nothing and reads no
  config for this. `pull: never` and `TOOLBOX_NO_UPDATE_CHECK` leave the labels
  out, which is the whole opt-out: no new config key. So does a Shell without
  the state mount, which has nowhere to publish.
- **The daemon reclaims what it downloads.** After each pass it runs the
  [Image Reclamation](../../CONTEXT.md#image-reclamation) sweep, which
  otherwise runs only behind an attached terminal: someone who uses only
  `toolbox herdr` and `toolbox orca` would keep every superseded image. The
  sweep removes images, never containers, and Docker refuses one a container
  still uses. That refusal is what makes it safe to sweep while the Shell is
  still behind, where an attached session waits until its container runs the new
  image. `image_reclaim: false` is recorded on the Shell too. The sweep matches
  by repository, whatever the tag, so a repository is swept only when every
  Shell recorded on it allows it.
- **In an Orca pane the advice is `toolbox orca`.** The banner names
  `toolbox-reload` wherever the reload marker is set, and nothing drops the
  marker for Orca's terminals. In one that inherits it (not verified), the
  command would end the terminal with no host process to recreate the Shell.
  Where `ORCA_PANE_KEY` is set, the banner names `toolbox orca`, with the
  `--profile` the Shell was started with, and `toolbox-reload` refuses, as both
  already do for herdr.app. A `toolbox orca shell` terminal has a host process and keeps
  `toolbox-reload`.
- **The notification is about the image only.** A newer CLI stays with the
  banner.
- **`osascript` on macOS, `notify-send` on Linux** when installed; otherwise
  the daemon's log is the only trace.

## Considered Options

**Recreate automatically.** Rejected for ADR 0026's reason: an agent waiting at
its prompt is a live process.

**A poller inside the container.** Rejected for ADR 0027's reason: a second
detector over another transport.

**One check when the Shell starts or is joined.** Rejected: it goes stale on a
Shell left up for days, which is the case at hand.

**The banner alone.** Rejected: it renders at a zsh prompt, and these Shells
mostly show an agent.

**Check without downloading.** Rejected: it needs a second poll path and new
banner words, and the person then waits for the download after the yes. The
price of downloading is bandwidth on every publish.

**Leave reclamation to the next attached shell.** Rejected: on a host that
only runs these Shells there may never be one.

**A signed notifier app**, for its own icon and a click that acts. Rejected as
out of proportion; the text names the Shell and the command instead.

## Consequences

- Without an installed bridge daemon there is no notice. The `bridge: false`
  config key drops a Shell's bridge mounts and does not affect it.
- A Shell created before the labels exist is not announced until it is
  recreated once.
- A Shell running a local `toolbox build` has no repo digest to compare, so it
  is not announced. The join-time offer still sees local builds.
- Herdr Core Shell and Orca Shell of one profile share the banner cache. On
  different images, the banner can stay silent in one of them. The notification
  compares each Shell on its own and is not affected.
- The daemon starts to depend on Docker, and must keep serving its routes when
  Docker is unreachable. A service manager does not pass on the login shell's
  `DOCKER_HOST`, so a daemon on a non-default socket may be out of reach; the
  log says so.

## Before building

**Check on a Mac host first:** that the launchd job reaches Docker, and that a
notification `osascript` posts from it is permitted and shown. If either fails,
this decision is reopened.
