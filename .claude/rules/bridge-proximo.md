---
paths:
  - "internal/bridge/**"
  - "internal/proximo/**"
  - "internal/version/**"
  - "internal/sessionplan/oauth.go"
  - "internal/sessionplan/oauth_test.go"
  - "internal/sessionplan/plan.go"
  - "internal/sessionplan/proximo_test.go"
  - "internal/container/reload.go"
  - "internal/container/reload_test.go"
  - "internal/container/detached_refresh.go"
  - "internal/container/detached_refresh_test.go"
  - "cmd/bridge.go"
  - "cmd/bridge_test.go"
  - "cmd/config.go"
  - "cmd/host.go"
  - "cmd/host_test.go"
  - "cmd/mounts.go"
  - "cmd/session.go"
  - "cmd/session_test.go"
  - "cmd/shell.go"
  - "cmd/shell_test.go"
  - "internal/build/assets/init.d/70-loopback-bridge.sh"
  - "internal/build/assets/entrypoint.sh"
---

# Bridge, proximo and shell-start guardrails

Meaning and rationale live in [`CONTEXT.md`](../../CONTEXT.md) and the linked
guides. This file carries only edit-time constraints and the tests that pin
them.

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
