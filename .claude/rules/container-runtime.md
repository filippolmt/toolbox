---
paths:
  - "internal/container/**"
  - "internal/sessionplan/**"
  - "internal/runplan/**"
  - "internal/dockertest/**"
  - "internal/reload/**"
  - "internal/teardown/**"
  - "internal/workspace/**"
  - "internal/dockeridentity/**"
  - "internal/ui/**"
  - "cmd/**"
---

# Container runtime guardrails

Meaning and rationale live in [`CONTEXT.md`](../../CONTEXT.md) and the linked
guides. This file carries only edit-time constraints and the tests that pin
them.

## Session composition and container creation

- **One composition root:** `cmd.startSession(sessionIntent)` assembles every
  session. `shell` resolves its arguments into an intent; a new entry point
  must not duplicate migration, bridge-tip, image-digest, planning or attach sequences.
  Preserve the order handover → client → plan → signal context → attach.
  `TestStartSessionPlansWhatTheIntentDescribes` and
  `TestStartSessionLeavesNoPlanSideEffectsWhenTheClientFails` pin the observable
  half. → [Session Intent](../../CONTEXT.md#session-intent)

- **Session Plan owns design-time inputs:** image, binds, ports, env, command,
  working directory, name, hostname and security options cross
  `sessionplan.Plan`. Host UID/GID and daemon filesystem state stay at the
  Docker edge in `dockeridentity.Resolve`; do not put them into the plan.
  `TestPlanHostnameAliasesContainerName`, `TestPlanRejectsOverlongContainerName`,
  `TestSockPathMatchesMountplanDefault` and
  `TestDockerSockGroupsIncludesRootForDesktopCase` pin the boundary. →
  [Session Plan](../../CONTEXT.md#session-plan), [mount rules](mounts.md)

- **Host platform env:** every session receives `TOOLBOX_HOST_OS` and
  `TOOLBOX_HOST_ARCH` from the host CLI runtime. `uname` inside the container is
  the wrong machine. `TestPlanInjectsHostPlatform` pins the pair.

- **Host timezone env:** `TZ` comes from the
  [Declared Host](../../CONTEXT.md#declared-host), resolved once at the cmd
  edge; a `TZ` in the effective config env suppresses it instead of
  duplicating the key. `TestHostTimezoneResolvesTheHostZoneInPrecedenceOrder`,
  `TestPlanPropagatesTheHostTimezone`. → [configuration](../../docs/configuration.md#env-passthrough)

- **Workspace paths:** validate colon-free absolute host paths but keep symlinks
  unresolved, so mount source and container identity remain the path the user
  chose. A singleton Shell resolves them only to refuse a workspace that is
  or contains the home and to compare a join's workspace with the running
  one; its plan keeps the path unresolved. Pinned by
  `TestValidateRejectsColon`, `TestResolveKeepsASymlinkedCWD`,
  `TestResolveExplicit` and `TestPlanSingletonKeepsASymlinkedWorkspace`.

- **Container-create state is immutable:** changed binds, env, ports, hostname,
  tmpfs or peer namespace require recreation. Create-time port conflicts fail
  before image refresh; reattach-only mismatches warn after refresh settles.
  `TestShellPreflightsThePortConflictBeforeItOffersToRefresh` and
  `TestShellStartWarnsAboutAContainerItIsActuallyJoining` pin the split. →
  [container lifecycle](../../docs/internals/container-lifecycle.md)

- **Shell phase order:** preflight before refresh, refresh before overlay build,
  digest restamp before create, reload casualty enumeration before teardown.
  Keep these in `internal/container/ordering_test.go`; ordinary value tests do
  not observe reordering.

- **npx exec trees:** when a bind targets `/home/toolbox/.npm`, overlay `_npx`
  with an executable per-container tmpfs owned by the runtime UID/GID. No
  parent bind means no overlay; an explicit child bind wins. This is Docker-edge
  scratch storage, not a configurable Mount Plan row. Pinned structurally by
  `TestShellKeepsNpxExecTreesOffTheNpmCacheBind` and
  `TestShellDoesNotOverrideNpxMountChoices`, semantically by the real-daemon
  `TestNpxExecTmpfsRunsInstalledBinsAsTheSessionUser`. →
  [Tool Cache](../../CONTEXT.md#tool-cache),
  [ADR 0015](../../docs/adr/0015-tool-caches-persist-as-one-bind-per-tool.md)

- **Other create invariants:** codex always gets `seccomp=unconfined`; container
  hostname equals the validated container name; session containers use
  `AutoRemove`, a Detached Shell included; asynchronous diagnostics use
  `ui.InfoAsyncf` so raw terminals receive CRLF. Pinned by
  `TestShellSetsCodexSecurityOptByDefault`,
  `TestShellPassesPlanHostname`, teardown tests and
  `TestInfoAsyncfReturnsTheCarriage`.

- **Every flag is named in `docs/commands.md`:** under its command's
  `## toolbox <cmd>` section, in that section's flag table when it has one, a
  subcommand's on a line naming the subcommand or in a
  `### toolbox <cmd> <sub>` table. Pinned by
  `TestCommandsDocFlagTablesMatchTheirCommand` and
  `TestCommandsDocMentionsEveryFlag`. → [commands](../../docs/commands.md)

## Session reload and peer messaging

- **Reload ownership:** the zsh function writes the marker; `cmd` performs the
  re-exec; `container.Shell` returns the typed handover and suppresses ordinary
  teardown. Re-entry carries changed idempotent flags and drops create-only
  arguments. The order is verify image → enumerate casualties → remove and wait
  → create. Pinned by `TestReloadMarkerContract`,
  `TestShellReloadVerifiesBeforeItDestroys`,
  `TestShellReentryClassifiesEveryFlag` and real-daemon
  `TestReloadReplacesTheContainer`. → [Session Reload](../../CONTEXT.md#session-reload)

- **Peer messaging remains opt-in:** both the shared PID namespace and the
  `toolbox-cc-socks` volume must succeed or the session degrades to neither.
  The volume is host-global, ignores profiles, and is initialised as the runtime
  user with private permissions. That initialiser (also the Orca and Herdr
  Core Shells' volumes') is waited for with `next-exit`, removed, and on
  failure rolled back, each under its own deadline. The peer anchor uses the
  base image and tini as PID 1; stale replacement fails closed while any holder is possible.
  `TestShellPeerRuntimeUsesTheBaseImageNotTheOverlay`,
  `TestShellPeerAnchorReapsOrphans`, `TestShellPeerKeepsHeldStaleAnchor`,
  `TestEnsureOwnedVolumeBoundsTheInitWait`,
  `TestEnsureOwnedVolumeBoundsTheInitRemoval`,
  `TestEnsureOwnedVolumeBoundsTheRollback` and real-daemon
  `TestPeerMessagingMechanism` and `TestOwnedVolumeInitReportsAnInitThatFails`
  pin the contract. Mount ownership is
  governed by [mount rules](mounts.md). →
  [Peer Anchor](../../CONTEXT.md#peer-anchor),
  [peer lifecycle](../../docs/internals/container-lifecycle.md#peer-anchor-reaping)

- **Real-daemon tag:** `dockergate` means “needs the daemon and built image”, not
  a feature. The workflow runs every tagged gate without `-run`; new gates live
  beside the owning package and use `IMAGE_TAG`. Tests must assert the mechanism
  rather than third-party output.
