---
paths:
  - "internal/container/**"
  - "internal/sessionplan/**"
  - "internal/runplan/**"
  - "internal/imageplan/**"
  - "internal/imageprefetch/**"
  - "internal/imagefreshness/**"
  - "internal/imagereclaim/**"
  - "internal/imageref/**"
  - "internal/dockertest/**"
  - "internal/reload/**"
  - "internal/teardown/**"
  - "internal/workspace/**"
  - "internal/dockeridentity/**"
  - "internal/version/**"
  - "internal/ui/**"
  - "internal/proximo/**"
  - "internal/bridge/**"
  - "cmd/**"
  - "internal/build/assets/init.d/70-loopback-bridge.sh"
  - "internal/build/assets/init.d/80-orca.sh"
  - "internal/orca/**"
  - "internal/herdrcore/**"
  - "internal/build/assets/entrypoint.sh"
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

- **A Detached Shell survives shell exit, and nothing else makes one:** only a
  detached create, or a create replacing a container that carries the label
  (accepted refresh, Session Reload), writes it, and no terminal exit removes
  a container that carries it. Pinned by
  `TestShellStartRecreatesADetachedShellDetached`,
  `TestShellStartRecreatesAnOrdinaryShellOrdinary`,
  `TestShellReloadKeepsADetachedShellDetached`, `TestOnShellExitSparesDetachedShell`,
  `TestShellDetachedCreatesWithoutExec`,
  `TestShellDetachedRefusesAnUnlabelledContainer`,
  `TestShellDetachedRefusesBeforeImageWork`,
  `TestShellDetachedJoinsALabelledContainer`,
  `TestShellDetachedJoinStillWarnsOnPublishMismatch`,
  `TestShellExitLeavesADetachedShellRunning`,
  `TestStopByNameRemovesADetachedShell` and `TestStopAll`. A detached
  create also records the Profile's `--share` set (`toolbox.share`), which
  `toolbox orca shell` / `toolbox herdr shell` plan with and refuse to
  override, and which `toolbox orca` / `toolbox herdr` plan a running Shell
  with, a refresh included, reporting a differing flag as they report a
  workspace they keep (`startShare` plans it, `reportKeptShare` reports
  it); an unlabelled Shell takes the
  flag:
  `TestShareLabelRecordsTheCanonicalShareSet`,
  `TestShareTellsAnEmptySetFromNoRecord`,
  `TestCanonicalShareDropsTokensThatChangeNoBind`,
  `TestPlanCarriesTheProfilesShareSet`,
  `TestShellDetachedRecordsItsShareSet`,
  `TestOrcaShellPlansTheRecordedShareSet`,
  `TestHerdrShellPlansTheRecordedShareSet`,
  `TestStartPlansTheRecordedShareSet`,
  `TestStartRefreshAcceptedKeepsTheRecordedShareSet`,
  `TestStartUnreadableRereadPrintsNoShareReport`,
  `TestStartOnAVanishedShellReportsTheShareSetItPlanned`. →
  [Detached Shell](../../CONTEXT.md#detached-shell)

- **The Orca Shell is planned, not assembled:** `toolbox orca` reaches the
  container through `startSession` like `shell`; `PlanInput.OrcaVersion` is
  the only switch, and `sessionplan.Plan` derives the name, the loopback
  publish of `OrcaPort`, the env gate, the per-Profile data volume bind
  with `ORCA_USER_DATA_PATH` on it (never the state mount: a Host Share bind
  cannot hold Orca's sockets), `TOOLBOX_ORCA_LOG` on the state mount,
  `Detached` and the host-port probe from it. The container edge creates and
  initialises the data volume before the create, through the same
  ensure/init/rollback as the peer socket volume. No cmd-side env, port,
  name or workspace check: the `dir` argument and `orca_workspace` pass the
  one check in `sessionplan`. Its init script stays gated on
  `TOOLBOX_ORCA_VERSION`, never blocks the entrypoint, and ends an attempt
  that has no server ready with a `fatal:` log line the host acts on; an
  install attempt first removes the `.install-*` directories a killed one
  left behind. Behind
  the gate its `--foreground` child links `~/_workspace` to
  `TOOLBOX_HOST_WORKSPACE`, re-pointing only a link, naming anything else
  there in a `warning:` line, and never failing the start on it
  (`TestOrcaInitLinksTheWorkspaceIntoTheHome`,
  `TestOrcaInitLinksOverAnOldLinkOnly`,
  `TestOrcaInitWithoutTheGateLinksNothing`). Before serving, it installs the
  served version's Orca Skills with `skills install --all --agent universal`
  only (never a link into the shared `~/.claude`), offline fallback included,
  and a failure is a `warning:` line, never a failed start; it then rewrites
  `~/.orca-skills/.claude/skills` whole from the bundle's names for Claude,
  a failed copy being a `warning:` line too
  (`TestOrcaInitInstallsTheSkillBundleForCodexAndPi`,
  `TestOrcaInitCopiesTheSkillBundleForClaude`,
  `TestOrcaInitServesDespiteAFailedClaudeSkillCopy`,
  `TestOrcaInitFailedSkillInstallLeavesClaudeNoStaleSkills`,
  `TestOrcaInitInstallsTheCachedVersionsSkillsOffline`,
  `TestOrcaInitServesDespiteAFailedSkillInstall`,
  `TestOrcaInitWithoutTheGateInstallsNoSkills`,
  `TestOrcaInitInstallsTheSkillBundleOverAManualInstall`).
  Pinned by `TestPlanOrcaShell`, `TestPlanOrdinaryShellCarriesNoOrca`,
  `TestPlanOrcaWorkspace`, `TestPlanOrcaWorkspaceRefusals`,
  `TestPlanOrcaRefusesHashShapedProfile`,
  `TestOrcaRefusesAMalformedVersionBeforePlanning`,
  `TestPlanOrcaDataInitNameIsNoOrcaShellName`,
  `TestShellOrcaShellInitialisesItsDataVolumeBeforeCreate`,
  `TestShellOrcaShellReusesItsDataVolume`,
  `TestShellOrcaShellRemovesADataVolumeWhoseInitFailed`,
  `TestOrcaInitLogsToTheStateMountApartFromTheData`,
  `TestShellHostPortProbeFailsBeforeCreate`,
  `TestOrcaInitWithoutTheGateDoesNothing`,
  `TestOrcaInitRefusesAChecksumMismatch`,
  `TestOrcaInitFailsOfflineWithAnEmptyCache`,
  `TestOrcaInitKeepsNewerVersionsOnADowngrade`,
  `TestOrcaInitFailsWhenTheInstallStopsUnexpectedly`,
  `TestOrcaInitFailsWhenTheServerStopsBeforeReady`,
  `TestOrcaInitRemovesAStaleInstallDirectory`,
  `TestOrcaKeepsTheOrcaShellWhenItsServerStopped` and
  `TestOrcaStopsTheOrcaShellWhenNoServerIsReady`. Pairing reaches the desktop
  app only through the `orca.Desktop` seam, which refuses a link that is not
  `orca://` and a Spotlight result that is not an absolute `.app`; an
  environment already there is left alone unless it points at the endpoint
  the running server offers pairings for (so toolbox created it) and both
  runtime IDs are known and differ, and no error carries the pairing code.
  Pinned by
  `TestOrcaMakesNoPairingCallWhenTheAppHasTheEnvironment`,
  `TestOrcaRePairsAnEnvironmentOfAnotherServer`,
  `TestOrcaJoinRePairsAnEnvironmentOfAnotherServer`,
  `TestPairKeepsAnEnvironmentUnlessItIsKnownToBeAnotherServers`,
  `TestPairKeepsAnEnvironmentThatPointsElsewhere`,
  `TestOrcaPairRemovesAndReAddsTheEnvironment`,
  `TestMacDesktopKeepsThePairingCodeOutOfItsErrors`,
  `TestMacDesktopRefusesALinkThatIsNotOrcas` and
  `TestMacDesktopTakesOnlyAbsoluteAppPathsFromSpotlight`. `toolbox orca shell`
  plans with the running Orca Shell's `OrcaVersion` plus `OrcaAttach` and
  re-enters itself on reload; a join reports the latest start's state:
  `TestShellOrcaAttachLeavesTheOrcaShellRunning`,
  `TestOrcaShellPlansTheRunningOrcaShellAndReentersIt`,
  `TestOrcaShellWithoutAnOrcaShellPointsAtToolboxOrca`,
  `TestOrcaJoinMakesNoCreateAndPrintsStateAndEndpoint`,
  `TestOrcaJoinWithoutADirReportsTheRunningOrcaShell`,
  `TestOrcaJoinReportsAWorkspaceMismatch`,
  `TestWaitPairingReportsTheLatestStartsState`,
  `TestOrcaInitLogsTheServerStopping`. `toolbox orca stop` with none is
  quiet: `TestOrcaStopWithoutAnOrcaShellIsQuiet`. →
  [Orca Shell](../../CONTEXT.md#orca-shell)

- **The Herdr Core Shell is planned, not assembled:** `toolbox herdr` reaches
  the container through `startSession`; `PlanInput.HerdrCore` is the only
  switch (`HerdrAttach` only drops `Detached` for `toolbox herdr shell`), and
  `sessionplan.Plan` derives the name, the per-Profile state bind from
  `<mounts root>/herdr-core` at `sessionplan.HerdrCoreStateTarget`, its
  sockets on a tmpfs at `XDG_RUNTIME_DIR` (`SessionPlan.RuntimeDir`: a Host
  Share bind cannot hold one), the retired state volume to migrate
  (`SessionPlan.Migration`), the workspace (`dir`, else `herdr_workspace`; a
  running Shell's own, which `cmd` hands in as `HerdrRunning`, is planned
  instead, the request kept for the report), `Detached` and `RefreshOnJoin`.
  A run on a running Shell joins it and reports a workspace mismatch, and
  creates only on an accepted Detached Shell Refresh (below). The container
  edge mounts the tmpfs and moves a retired `toolbox-herdr-data*` volume onto
  a bind holding no state (Finder's `.DS_Store` aside), removing it only
  after the copy succeeded; the copy has its own deadline
  (`TestShellHerdrCoreShellMigratesItsRetiredVolume`,
  `TestShellHerdrCoreShellMigratesOntoABindHoldingOnlyDSStore`,
  `TestShellHerdrCoreShellCopyOutlivesTheInitialiserDeadline`,
  `TestMigrateVolumeMovesFilesAndLeavesSocketsBehind`). The host's herdr-core is
  reached only through the `herdrcore.Host` seam, and the `--via` line only
  from `herdrcore.Via` on the planned container name: hc runs it as an sh
  line. A known machine on the Shell's `--via` line is left alone on a
  running Shell that still holds herdr-core's binary, updated on a container
  the run created or one that lost the binary (its `hc` was in the old
  writable layer), removed and added under `--reregister`. A machine of that
  name on another connection is refused (named with its target and
  `--reregister`) and left untouched unless `--reregister`. Without `hc` the
  Shell stays and a warning on stderr gives the add command. A Shell the run
  created that herdr-core cannot register, or whose machine is refused, is
  removed. Pinned by `TestPlanHerdrCoreShell`,
  `TestPlanOrdinaryShellCarriesNoHerdrCore`,
  `TestPlanHerdrCoreRefusesHashShapedProfile`,
  `TestPlanHerdrCoreWorkspace`, `TestPlanHerdrCoreWorkspaceRefusals`,
  `TestShellHerdrCoreShellMountsAPrivateRuntimeDir`,
  `TestViaIsBuiltFromTheContainerName`, `TestCLIReportsAMissingHCDistinctly`,
  `TestHerdrStartsTheHerdrCoreShellAndAddsItsMachine`,
  `TestHerdrRemovesANewShellWhoseMachineAddFailed`,
  `TestHerdrRerunOnARunningShellWithItsMachineChangesNothing`,
  `TestHerdrNewShellWithItsMachineUpdatesIt`,
  `TestHerdrRunningShellWithoutHerdrCoreBinaryUpdatesItsMachine`,
  `TestHerdrRefusesASameNameMachineOnAnotherConnection`,
  `TestHerdrRefusalRemovesANewShell`,
  `TestHerdrReregisterReplacesASameNameMachineOnAnotherConnection`,
  `TestHerdrReregisterRemovesAndAddsTheMachine`,
  `TestHerdrWithoutHCKeepsTheShellAndPrintsTheAddCommand`,
  `TestHerdrJoinsARunningShellOnItsWorkspace`,
  `TestHerdrJoinReportsAWorkspaceMismatch`,
  `TestHerdrShellReentersTheRunningShell`,
  `TestHerdrShellWithoutAShellPointsAtToolboxHerdr` and
  `TestHerdrStopWithoutAHerdrCoreShellIsQuiet`. →
  [Herdr Core Shell](../../CONTEXT.md#herdr-core-shell)

- **A Detached Shell Refresh is offered, never taken:** only a plan carrying
  `RefreshOnJoin` (`toolbox herdr` and `toolbox orca`, never `HerdrAttach` or
  `OrcaAttach`) leaves `joinDetached` for the image work on a running Detached Shell; every
  other detached join returns before it. The decision goes through Image
  Freshness (`StartRefresh`) to `imageplan.Sync` with `ReasonRefresh`: the
  store against the container's digest always, the registry against the store
  through `AheadOfStore` unless `pull: never`, `TOOLBOX_NO_UPDATE_CHECK` or
  no tty; the store half compares image IDs when the Shell runs the base, so
  a local build is seen every time. Quiescence is judged against the Shell
  kind's own baseline, the kind read off the plan (`SessionPlan.OrcaVersion`),
  never off its env. Its unanswered window answers yes only on a quiescent
  Shell, and a failed `ContainerTop` is not quiescent. The container edge
  hands the offer facts (versions, workspaces), and `imageplan` words them. A
  yes is honoured as `Replace` after the pull and the overlay; the second
  read removes the Shell asked about, pre-flighting the create first, and
  keeps one another run put there. A decline neither postpones nor
  recreates. What `toolbox herdr` and `toolbox orca` do after a
  replacement: →
  [Detached Shell Refresh](../../CONTEXT.md#detached-shell-refresh). Pinned by
  `TestPlanHerdrAttachOffersNoRefresh`,
  `TestPlanOrcaShell`,
  `TestPlanOrcaAttachOffersNoRefresh`,
  `TestPlanHerdrCoreKeepsTheRunningShellsWorkspace`,
  `TestSyncRefreshOffersOnEitherComparison`,
  `TestSyncRefreshFromTheCacheLeavesTheAttemptStampAlone`,
  `TestSyncRefreshPrintsTheCasualtiesBeforeTheQuestion`,
  `TestPrepareStartTranslatesSettlementIntoLifecycleDirective`,
  `TestDetachedCasualtiesListsWhatAReplacementWouldEnd`,
  `TestDetachedCasualtiesOfAnIdleShellAreNone`,
  `TestDetachedCasualtiesKnowsHerdrCoresOwnProcessesOnly`,
  `TestDetachedCasualtiesOfAnIdleOrcaShellAreNone`,
  `TestDetachedCasualtiesOfABusyOrcaShellListTheAgent`,
  `TestDetachedCasualtiesJudgeEachKindByItsOwnBaseline`,
  `TestDetachedCasualtiesKnowsTheOrcaServersScriptsOnly`,
  `TestShellOrcaRefreshYesReplacesTheOrcaShellAndNoLeavesIt`,
  `TestShellOrcaRefreshNamesTheVersionChange`,
  `TestShellOrcaRefreshNamesTheWorkspaceChange`,
  `TestShellHerdrRefreshNamesNoWorkspaceChange`,
  `TestShellDetachedRefreshObservesTheImageIDOfABaseShellOnly`,
  `TestHerdrRefreshAcceptedReportsTheWorkspaceItKept`,
  `TestHerdrOnAVanishedShellReportsTheWorkspaceItPlanned`,
  `TestHerdrUnreadableRereadPrintsNoJoinReport`,
  `TestShellDetachedRefreshYesReplacesTheShellDetached`,
  `TestShellDetachedRefreshNotTakenJoinsTheShellUntouched`,
  `TestShellDetachedRefreshKeepsTheShellWhenTheOverlayCannotBuild`,
  `TestShellDetachedRefreshKeepsAShellReplacedWhileTheQuestionStood`,
  `TestShellDetachedJoinWithoutTheSwitchOffersNothing`,
  `TestShellDetachedRefreshObservesQuiescence`,
  `TestShellDetachedRefreshPullsBuildsAndPreflightsBeforeTheTeardown`,
  `TestShellOrcaRefreshYesIsNotRefusedOverItsOwnPort` (the pre-flight does
  not count the ports the running Shell being replaced frees),
  `TestShellOrcaRefreshKeepsAShellReplacedWhileTheQuestionStood` (it runs
  after the second read, only when a create follows),
  `TestHerdrRefreshAcceptedUpdatesTheMachineWithoutAJoinReport`,
  `TestOrcaRefreshAcceptedWaitsForTheNewServerWithoutAJoinReport` and
  `TestWaitPairingWaitsPastAnEarlierServersStopLine`. →
  [Detached Shell Refresh](../../CONTEXT.md#detached-shell-refresh),
  [ADR 0026](../../docs/adr/0026-a-running-herdr-core-shell-is-refreshed-on-offer.md)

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

## Image lifecycle

- **One freshness seam:** `internal/container` states create, stopped, running,
  replacement and attachment facts through one `imagefreshness.Session`; it
  never imports Image Plan or Image Prefetch directly. The session privately
  retains sync provenance, maps settlements to lifecycle directives and owns
  result invalidation. `TestContainerUsesOnlyTheImageFreshnessSeam`,
  `TestAttachReusesTheStartSync` and
  `TestReplacedInvalidatesPublishedFreshness` pin the seam. →
  [Image Freshness](../../CONTEXT.md#image-freshness)

- **Reference identity:** resolve image overrides through
  `imageref.ResolveImage`; repository-digest lookup has one spelling in
  `imageref.LocalRepoDigest`. `SessionPlan.Image` remains the base ref; a local
  overlay is a separate run-image value and never replaces it. Pinned by
  `TestLocalRepoDigest` and `TestShellPrefetchAndStampTrackTheBaseRefNotTheOverlay`.
  → [Image Ref Identity](../../CONTEXT.md#image-ref-identity),
  [Run Image](../../CONTEXT.md#run-image)

- **One synchronous image entry point:** Image Freshness drives
  `imageplan.Sync` with a Reason. Reload is silent and is the only reason that
  trusts the pull TTL; create/start may reach the start-up prompt. Keep
  `ReasonCreate` the zero value and do not add a second silent API.
  `imageplan.Ensure` guarantees local presence and never builds. Pinned by
  `TestSyncAsksBeforeSpendingTheDevelopersTime`,
  `TestSyncOnAReloadNeverAsks` and `TestSyncPullPolicyOnAReload`. →
  [Image Plan](../../CONTEXT.md#image-plan)

- **Reaped is not stopped:** `runplan.Compute` routes a stopped container that
  `runplan.DaemonReaps` reports to create, its ID in `Op.Reaped`; every `Compute`
  caller passes the op through `removeReaped` before it creates — by ID, never
  by name. Pinned by `TestComputeStoppedContainerByAutoRemove`,
  `TestShellRecreatesAContainerTheDaemonIsReaping`,
  `TestShellStartClearsAReapedContainerFoundOnTheReread` and
  `TestShellPeerClearsAReapedAnchorBeforeCreating`. →
  [Run Plan](../../CONTEXT.md#run-plan)

- **Prompt settlements are typed:** only `OutcomeAccepted` recreates a stopped
  container. `ReasonStart` defaults elapsed input to no; interruption neither
  declines nor stamps. Pull, overlay build, port preflight and a fresh inspect
  all happen before removal; the preflight follows the fresh inspect, so a
  container a sibling started meanwhile is joined, not refused. Pinned by
  `TestOutcomeReadsBackAsTheCaseItIs`,
  `TestShellStartKeepsTheContainerWhenTheRecreateCannotSucceed`,
  `TestShellStartKeepsTheContainerWhenTheOverlayCannotBuild`,
  `TestShellStartRereadsTheContainerBeforeReplacingIt` and
  `TestShellStartJoinsASiblingHoldingThePublishedPorts`. →
  [Start-up Refresh Prompt](../../CONTEXT.md#start-up-refresh-prompt)

- **Prefetch state is cross-process:** each tick cancels its prior poll; every
  gated pass republishes the session axis from the local store; result updates
  merge under the permanent lock inode. Never delete that lock. A cached probe
  may answer whether to ask but must not claim a new sync or touch the attempt
  stamp. Pinned by `TestStartCancelsAHungPollAtTheNextTick`,
  `TestPollPreservesAConcurrentAxisPublicationAcrossProcesses`,
  `TestResultLockIsReleasedWhenTheHolderExits` and
  `TestAheadOfStoreDoesNotClaimAProbeItReadFromTheCache`. →
  [Image Prefetch](../../CONTEXT.md#image-prefetch)

- **Image reclamation:** start only after the current container references the
  new base image. Nominate tagless images carrying the resolved repo digest,
  excluding the kept digest; never use `dangling=true`, force or prune children.
  Announce only actual removals through the asynchronous writer. Pinned by
  `TestSweepLeavesEverythingElseAlone`,
  `TestSweepNeverForcesAndNeverPrunesChildren` and
  `TestShellReclaimsOnlyOnceTheContainerReferencesTheImage`. →
  [Image Reclamation](../../CONTEXT.md#image-reclamation)

- **Declared Docker surface:** daemon-using leaf packages declare narrow,
  unexported interfaces. `internal/container` keeps the
  full client because it hands it onward, and only `cmd/` imports it (depguard
  `container-edge` in `.golangci.yml`). Keep container seam vars as wrappers,
  and never make `dockertest.Fake` satisfy the full client accidentally. Pinned
  by `TestFakeIsNotAnAPIClient` and `TestFakeZeroValueRefusesEveryCall`. The
  overlay builder follows [image-build rules](image-build.md).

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

## Bridge, proximo and shell-start assets

- **Loopback bridge:** `-B` is for IPv4 loopback-bound OAuth listeners only;
  wildcard listeners use plain publish flags. Keep Node's IPv4-first setting
  until the bridge is dual-stack. OAuth presets and the documented survey move
  together. → [loopback bridge](../../docs/commands.md#loopback-bridge)

- **Bridge transports:** Linux prefers the bound Unix socket; TCP fallback runs
  only when curl returns no HTTP status. Editor/proximo shims propagate failure;
  `xdg-open` intentionally does not. Host editor paths are translated in the
  shim, never in the daemon. Every route the daemon serves is named in
  `docs/bridge.md`'s Security boundary
  (`TestBridgeContract_EveryRouteIsInTheSecurityBoundary`). → [bridge](../../docs/bridge.md)

- **Sound handoff:** `paplay` is the probed shim name. Payloads are bytes, one
  player runs at a time, skipped overlap still returns success, and the reaper
  logs exit status, duration and stderr. Keep `cmd.Stderr` as an `*os.File` so
  `Wait` follows the player rather than a copy goroutine. Pinned by
  `TestBridgeContract_ShimMatchesGo`, `TestPlaySoundSkipsAChimeWhileAPlayerIsStillRunning`
  and `TestPlaySoundLogsWhatThePlayerWroteToStderr`. →
  [Sound Handoff](../../CONTEXT.md#sound-handoff)

- **Host Terminal Relay:** `/hc` runs only what `bridge.hcAllowlist` builds,
  on the host's own terminals, positionals after `--`, and a `send` only into
  an agent `hc get` reports ready (`bridge.hcReady`); widening it adds no hc
  flag that types into a dialog, waits, or reaches another machine. The off
  switch is read from the host's `~/.toolbox.yaml` alone and fails closed. `hc-host` signs sends from `TOOLBOX_HERDR_MACHINE`,
  set on the Herdr Core Shell alone. Pinned by `TestHCRelay_ArgvGate`,
  `TestHCRelay_SendOnlyToAReadyAgent`, `TestBridgeContract_HCAllowlistMatchesShim`,
  `TestBridgeContract_ShimMaxTimeOutlastsTheDaemon`, `TestHCRelayOff_ReadsTheGlobalConfigAlone`,
  `TestHCRelay_OffRefusesEveryVerb`, `TestDoctorWarnsAHostOnlyKeyInAProjectLayer`,
  `TestEnterOnAHostOnlyKeyInTheRepoScopeRefuses`
  and `TestHCHostShimSignsSendsAndNeedsTheHerdrCoreShell`. →
  [Host Terminal Relay](../../CONTEXT.md#host-terminal-relay)

- **Bridge install context:** install/uninstall refuse root because both service
  managers are per-user. Uninstall treats failure to remove the currently
  mounted state dir as a warning only after token absence is provable; legacy
  state remains strict. Pinned by `TestCheckNotRoot`, `TestStateDirOutcome` and
  `TestUninstallSummary`.

- **Session-start bridge refresh:** `bridge.CheckAtSessionStart` never
  rewrites the unit, never restarts a unit that names another binary, makes no
  launchctl/systemctl call when the `/healthz` build identity matches
  `version.Build`, and only warns on failure: the session always starts.
  Pinned by `TestCheckAtSessionStartNeverRestartsADaemonOfAnotherBinary`,
  `TestCheckAtSessionStartLeavesAMatchingDaemonAlone`,
  `TestCheckAtSessionStartWithoutTheBridgeOnlyPrintsTheTip`,
  `TestCheckAtSessionStartWarnsAndCarriesOn`,
  `TestHandler_HealthZReportsTheBuildIdentity`, and
  `TestBuildsStampTheBuildIdentity` for the ldflags that identity relies on. →
  [refresh after an update](../../docs/bridge.md#refresh-after-an-update)

- **Credential no-prompt:** the credential shim sends `no_prompt` only when
  `GCM_INTERACTIVE` says never, and the daemon silences the host helpers for
  that request alone; an older shim or daemon on either side keeps today's
  behaviour. Pinned by `TestCredentialShimSendsNoPromptOnlyWhenGCMMustNotPrompt`,
  `TestHandler_CredentialForwardsNoPrompt` and
  `TestRunHostCredential_NoPromptSilencesHostHelpers`. → [bridge](../../docs/bridge.md#git-credentials)

- **Credential helper lookup:** resolve plain helper names through git's exec
  path before `PATH`, matching git itself. `TestCheckHostCredentialHelper` and
  `TestLookHelperIn` pin the composition.

- **Git on a Host Share:** register system-scope `safe.directory=*` before
  init, idempotently and non-fatally. Only for a workspace on a type the
  [Host Share](../../CONTEXT.md#host-share) is known to report, register
  `core.checkStat=minimal`; a Docker Desktop share of any other type warns.
  Keep both blocks under the shared gitconfig lock. Pinned by
  `TestSafeDirectoryRegistration`, `TestHostShareCheckStatRegistration` and the
  image smoke test. → [shell start](../../docs/internals/shell-start.md)

- **Proximo gate and projection:** derive `proximo.Resolve` once per
  configuration at each command edge and thread the answer through planning;
  do not re-run it for mount lookups. `proximo-hosts` owns route discovery and
  `/etc/hosts` projection: entrypoint completes one bounded best-effort sync
  before the shell, then starts its watcher. Container creation never parses
  the inventory or lists routes. Trust setup stays in `entrypoint.sh`, not a
  catalog init script. Every line reaching `proximo-hosts.log` goes through
  `proximo-hosts-stamp` without hiding the sync's exit status, and the
  start-up trim rewrites the shared file in place, never by rename. The
  stamp ignores HUP, INT, QUIT and TERM, so it cannot die alone of them. The
  initial sync's whole pipeline runs under `timeout`, so the bound rests on
  timeout's own child alone. The watcher and its stamp run as those named
  scripts, with no wrapping shell, and both stay in `reloadBaseline` and
  `detachedBaseline`. Pinned by
  `TestResolveQueriesEachProximoPathOnceForEveryReader`,
  `TestPlanNeverRederivesTheProximoGate`,
  `TestStartSessionResolvesTheProximoGate`,
  `TestEntrypointSyncsProximoHostsBeforeTheWatcherAndShell`, the
  `TestProximoHosts*` runtime tests (`TestProximoHostsLog*` for the log,
  `TestProximoHostsLogWatcherRunsWithoutAWrappingShell` for the shape,
  `TestProximoHostsLogWatcherOutlivesASignalledStamp` for the coupling,
  `TestProximoHostsLogSyncStaysBoundedWhenAChildIgnoresTerm` for the bound),
  `TestFilterCasualties` and `TestDetachedCasualtiesOfAnIdleShellAreNone`. →
  [Proximo Route Projection](../../CONTEXT.md#proximo-route-projection),
  [proximo](../../docs/proximo.md)
