---
paths:
  - "internal/container/**"
  - "internal/sessionplan/**"
  - "internal/runplan/**"
  - "internal/teardown/**"
  - "internal/imageplan/**"
  - "internal/imagefreshness/**"
  - "internal/orca/**"
  - "internal/herdrcore/**"
  - "cmd/herdr.go"
  - "cmd/herdr_test.go"
  - "cmd/orca.go"
  - "cmd/orca_test.go"
  - "cmd/list.go"
  - "cmd/list_test.go"
  - "cmd/session.go"
  - "cmd/session_test.go"
  - "cmd/start_share_test.go"
  - "cmd/stop.go"
  - "internal/build/assets/init.d/80-orca.sh"
---

# Detached Shell guardrails

Meaning and rationale live in [`CONTEXT.md`](../../CONTEXT.md) and the linked
guides. This file carries only edit-time constraints and the tests that pin
them.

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
