---
paths:
  - "internal/container/**"
  - "internal/runplan/**"
  - "internal/imageplan/**"
  - "internal/imageprefetch/**"
  - "internal/imagefreshness/**"
  - "internal/imagereclaim/**"
  - "internal/imageref/**"
  - "internal/dockertest/**"
  - "internal/teardown/**"
  - "internal/orca/**"
  - "internal/herdrcore/**"
  - "cmd/build.go"
  - "cmd/session.go"
  - "cmd/session_test.go"
---

# Image lifecycle guardrails

Meaning and rationale live in [`CONTEXT.md`](../../CONTEXT.md) and the linked
guides. This file carries only edit-time constraints and the tests that pin
them.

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
