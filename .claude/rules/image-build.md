---
paths:
  - "internal/build/**"
  - "internal/catalog/**"
  - "internal/localimage/**"
  - "go.mod"
  - ".github/workflows/docker-publish-reusable.yml"
  - ".github/scripts/invalidation-floor.sh"
---

# Image build guardrails — the why lives in [`docs/internals/image-build.md`](../../docs/internals/image-build.md)

## Dockerfile layout

- **Fetch-stage COPYs sit below the whole RUN tail**, just above `USER toolbox`; every RUN stays above them and no tail RUN reads a copied file. → [build-layout](../../docs/internals/image-build.md#build-layout-parallel-fetch-stages--an-empty-tail), [Invalidation Floor](../../CONTEXT.md#invalidation-floor)
- **The final stage installs nothing from npm or pip** (`pnpm` exempt): `TestFinalStageInstallsNothingFromAPackageRegistry`. A new tool gets its own `fetch-*` stage, copied from `fetch-codex` (npm) or `fetch-graphify` (pip). → [moving a tool](../../docs/internals/image-build.md#moving-a-tool-into-a-fetch-stage)
- **Each version ARG sits immediately above the one RUN that consumes it**: `TestFinalStageARGsScopedToTheirRUN`.
- **`node-base` alone names the node image**: `TestNodeStagesShareOneBaseImage`.
- **An apt package a fetch stage cannot carry goes in the base apt layer**; a version-derived set is frozen there only behind a smoke-test guard like `playwright deps`.
- **`MAX_LAYERS` is one literal in `.github/scripts/invalidation-floor.sh`**; the gate's baseline is the `sha-<commit>` tag, not `:latest`. → [the gate](../../docs/internals/image-build.md#orderings-the-gate-and-its-baseline)

## Reproducible layers

- **Every fetch stage ends with `freeze-mtimes`**; one shipping a git checkout first runs `freeze-git` over each, before its `chmod -R a+rwX` — repack flag `-F`, addressing by `--git-dir`/`--work-tree`, never `-C`. `TestFreezeGitMakesACheckoutAFunctionOfItsCommit` runs the helper; `TestGitCheckoutStagesCallFreezeGit` holds the call sites. → [Fetch Nondeterminism](../../CONTEXT.md#fetch-nondeterminism)
- **No `FROM` is pinned by digest.**
- **A build-stage COPY copies `/out/ /`**, never a single file to a path; set modes in the stage, not on the COPY: `TestBuildStageCOPYsCopyWholeTree`.

## Image weight

- **Node package weight prune spares functional `.md`**: `prune-node-weight` excludes `skills`/`skill` dirs by name; a stage whose tool reads bundled `.md` ends with a `test -s` on it, as `fetch-playwright-cli` does. `TestPruneNodeWeightSparesSkillTrees`. → [node-prune](../../docs/internals/image-build.md#node-package-weight-prune)
- **A vendored runtime is deduplicated by symlink, after asserting its major matches the base image's**: `TestVendoredRuntimeAssertsMajorBeforeSymlink`. → [ADR 0016](../../docs/adr/0016-image-size-two-denominators.md)
- **A size claim names its denominator** (pull vs disk). The push step's `outputs:` and its `cache-to:` carry the same compression attributes. → [Size Denominator](../../CONTEXT.md#size-denominator)
- **Delete only from the layer that created the bytes**; the `__pycache__` purge follows the last run of the CLI it purges: `TestPycachePurgeFollowsTheLastCLIRun`. → [Creating Layer](../../CONTEXT.md#creating-layer)

## Docker and Go versions

- **Two Docker version streams** — `DOCKER_CLI_VERSION` and the `go.mod` moby modules move independently; `client.New(client.FromEnv)` negotiates. → [docker-streams](../../docs/internals/image-build.md#two-docker-version-streams)
- **`build`'s Docker surface is two unexported interfaces**, `localStore` (`ImageInspect`) and `imageBuilder` (`ImageBuild`) — no `client.APIClient`. `localimage.overlayBuilder` pairs them, and its `buildOverlay` seam var stays a wrapper, not an assignment. `dockertest.Fake` ([image-lifecycle.md](image-lifecycle.md)) never embeds `client.APIClient`. `TestLocalRepoDigest`, `TestBuildOverlayComposesFromBaseImageID`, `TestFakeIsNotAnAPIClient`. → [Declared Docker Surface](../../CONTEXT.md#declared-docker-surface)
- **Go's single source is the `go.mod` `toolchain` directive**; `ARG GO_VERSION` is a fallback every build path overrides — no Dockerfile pin, no Renovate manager for it. `golangci-lint`: one `GOLANGCI_VERSION` in the Makefile. → [go-version-sot](../../docs/internals/image-build.md#go-version-single-source-of-truth)
- **Tool versions are pinned, Renovate-bumped, installed unconditionally.** → [tool-pinning](../../docs/internals/image-build.md#tool-version-pinning)
- **Docker CLI checksum**: `fetch-docker` relies on pin + HTTPS (accepted risk T-01-08). → [docker-checksum](../../docs/internals/image-build.md#docker-cli-checksum)

## System setup

- **`~/.local/bin` stays the last `PATH` entry**, in the Homebrew `ENV`. Held by `~/.local/bin last on PATH` in `smoke-test.sh`. → [local-bin](../../docs/internals/image-build.md#localbin-on-path)
- **Passwordless sudo** via `/etc/sudoers.d/toolbox`, UID-agnostic; the smoke test asserts setuid `sudo`. → [sudo](../../docs/internals/image-build.md#passwordless-sudo)
- **Homebrew stays at `/home/linuxbrew/.linuxbrew`**, world-writable, with a system `safe.directory`, analytics and auto-update off. `entrypoint.sh` chowns `bin/` alone to the runtime UID at boot — never at build, never recursive. Held by the UID-501 block of `smoke-test.sh`. → [homebrew](../../docs/internals/image-build.md#homebrew)
- **The omz and Homebrew checkouts keep their updaters' layout**: `fetch-omz` on branch `master`, `fetch-brew` fetching `+refs/heads/*` with `origin/HEAD` set. Held by the UID-501 block of `smoke-test.sh`. → [updatable-checkouts](../../docs/internals/image-build.md#updatable-checkouts)
- **System gitconfig, never `--global`**, written by the Dockerfile and by `entrypoint.sh`. `http.version = HTTP/1.1` stays global and pinned in both `fetch-base` and the final stage: `TestGitHTTPVersionPinned`. → [system-git-settings](../../docs/internals/image-build.md#system-git-settings)
- **`/usr/local/bin/glab` is a flock shim** over `/usr/local/libexec/glab`; it never fails closed and never runs glab twice (no `flock -E` sentinel) — `internal/build/glab_flock_shim_test.go`. Everything calls the shim, never `libexec`. → [glab-flock-shim](../../docs/internals/shell-start.md#gitlab-git-credential-helper-glab)
- **A Credential Owner host never reaches the bridge**: `02-gh.sh` and `60-glab.sh` call `toolbox_own_credential_hosts` (`bin/agent-topology-lib.sh`), which owns a host only when both its helper and its record in `/etc/toolbox/credential-owners` land, and drops the helper of a host logged out of, under the gitconfig lock; the entrypoint clears the record before the Init Sequence; `git-credential-toolbox` declines a listed host on get, store and erase. `TestCredentialShimStandsBackForACredentialOwnerHost`, `TestGhInitOwns*`, `TestGlabInitOwnsItsAuthenticatedHosts`, `TestForgeInitDropsTheHelperOfAHostLoggedOutOf`, `TestForgeInitLeavesAHostItCannotRecordOnTheBridge`, `TestEntrypointResetsCredentialOwnersBeforeTheInitSequence`. → [Credential Owner](../../CONTEXT.md#credential-owner)
- **SSH host-key trust** is the baked `10-toolbox.conf`; the ssh mount stays read-only, no boot `ssh-keyscan`. → [ssh-host-key-trust](../../docs/internals/image-build.md#ssh-host-key-trust)
- **A new top-level embedded asset is 3 synced edits**: `//go:embed` in `internal/build/embed.go`, the Dockerfile `COPY`, and the expected list in `TestTarEmbeddedContext`.
- **`/usr/local/bin/claude` is the `bin/claude` wrapper**, not a symlink: it strips `DO_NOT_TRACK` and, in an Orca pane only, drops Orca's `orca-agent-view` sideload and prepends `--add-dir=$HOME/.orca-skills` when its `.claude/skills` exists (`TestClaudeWrapperInAnOrcaPaneAddsTheOrcaSkillsDir`, `TestClaudeWrapperAddsNoOrcaSkillsDirWithoutOne`; the directory is named in the tests once, `orcaSkillsDir`, for both scripts); `fetch-claude-code` asserts the path it execs. `TestClaudeWrapper*` and `claude DO_NOT_TRACK wrapper` / `claude Orca plugin filter` in `smoke-test.sh`. → [do-not-track](../../docs/internals/image-build.md#do_not_track--claude-wrapper)
- **A Claude Code env knob is 2 synced edits**: the "Claude Code env knobs" ENV block and the [privacy matrix](../../docs/internals/privacy.md#claude-code-env-var-matrix): `TestClaudeEnvKnobsMatchThePrivacyMatrix`.
- **A `smoke-test.sh` body is one single-quoted `-c` argument**: `TestSmokeTestBodiesKeepTheirSingleQuotes` names a line that would truncate it; the why sits beside the Results-line guard in the script.
- **All of `smoke-test.sh` sits in `main`, called as `main "$@"; exit`**, so an edit during a run cannot break that run: `TestSmokeTestIsParsedBeforeItRuns`; the why heads the script.
- **Every `smoke-test.sh` container that runs init.d mounts `-v "${PW_CACHE_MOUNT}"`**, the run's one Playwright cache; a `--entrypoint` run skips init.d and needs none: `TestSmokeTestInitContainersMountTheSharedPlaywrightCache`. → [playwright cache](../../docs/internals/shell-start.md#playwright-browser-cache-sync)
- **`/usr/local/bin/playwright-chromium` is the stable path to Playwright's Chromium**, exported as `CHROME_PATH`, never `IMPECCABLE_BROWSER` (which would also redirect impeccable's live overlay into the container). Held by `playwright-chromium wrapper` in `smoke-test.sh`. → [playwright-chromium](../../docs/internals/image-build.md#playwright-chromium-wrapper)
- **`/usr/local/bin/codegraph` is the `GIT_OPTIONAL_LOCKS=0` shim**, not a symlink; the smoke test asserts it. → [codegraph-optional-locks](../../docs/internals/image-build.md#codegraph-optional-locks-wrapper)
- **`/usr/local/bin/pi` is the wrapper that loads the agent-instructions and agent-guardrails extensions**, not a symlink; `bare_subcommands` in `bin/pi` is the one subcommand list and tracks `pi --help`. Held by the `Agent instructions` block of `smoke-test.sh`. → [agent-instructions](../../docs/internals/image-build.md#agent-instructions)
- **`agent-instructions.md` is the one source of the agents' image-wide instructions**: Claude Code, Codex and pi each get it, never a per-agent copy. Held by the `Agent instructions` block of `smoke-test.sh`. → [agent-instructions](../../docs/internals/image-build.md#agent-instructions)
- **Foreign-Arch Runtime links are arm64-only** (the `TARGETARCH=arm64` branch of the `ln` RUN), into the `android-sdk` mount's Target: `TestForeignArchRuntimeSymlinksAreArm64OnlyAndPointIntoTheSdkBind`, `TestAndroidEnvMigratesTheLegacyForeignArchRuntime`, `TestAndroidSdkInstallOnArm64RefreshesAnExistingForeignArchRuntime`, `TestAndroidSdkInstallOnArm64KeepsTheExistingRuntimeAfterARefreshFailure`, `TestAndroidSdkInstallSerializesConcurrentRuntimeRefreshes`, and `foreign-arch links arm64-only` in `smoke-test.sh`. → [Foreign-Arch Runtime](../../CONTEXT.md#foreign-arch-runtime)
- **Android installer locks stay non-nested and fatal**: runtime lock as narrow as it is, [Mutation Lock](../../CONTEXT.md#android-installer-mutation-lock) over every shared mutation, no unlocked fallback: `TestAndroidSdkInstallSerializesConcurrentMutationsAfterTheRuntime` and `TestAndroidSdkInstallRuntimeRefreshDoesNotWaitForConcurrentMutations`.

## Synced edits

- **`init.d/<NN>-<tool>.sh` is 3 synced edits**: the script, `InitScript` on its `internal/catalog/catalog.go` row, the `count -ne N` gate and message in `smoke-test.sh`. `TestCatalogInitDBijection`; `TestSmokeTestInitDCountLiteral` derives the numbers — don't count by hand.
- **Shell completion is 2 synced edits**: write `_<tool>` to `/out/usr/share/zsh/vendor-completions/` in the tool's own fetch stage, before `freeze-mtimes`, path literal; bump the `-ge N` floor in `_zsh_vendor_completions_check`. `TestSmokeTestVendorCompletionsFloor` names N; loop-written or apt-shipped ones go in `vendorCompletionsUnparseable`. → [shell-completions](../../docs/internals/image-build.md#shell-completions)

## Global skills and Repo Install Refresh

- **A tool's agent skill is baked by its fetch stage** into `/usr/local/share/toolbox/skills/<tool>`, from the pinned release, ending in a `test -s` on its `SKILL.md`; its init.d member installs it with `toolbox_sync_skill <tool>` and never fetches or regenerates it at start: `TestGlobalSkillInitsInstallTheBakedCopy`, `TestSyncSkill*`, the `Global skills` block of `smoke-test.sh`. → [Global Skill](../../CONTEXT.md#global-skill)
- **No init.d member reads `$PWD`**: per-repo installs run only from `bin/toolbox-refresh`, from the git root, in a repo already opted in (`TestNoInitScriptReadsTheWorkspace`, `TestToolboxRefresh*`).
- `toolbox-refresh`'s graphify matcher narrowing stays rename-aware, dropping the graphify-owned entries already parked at the narrowed matcher (the `toolbox-refresh graphify` block of `smoke-test.sh`); `graphify hook install` keeps tracked hooks clean (`.github/scripts/test-graphify-hooks.sh`).
- Each agent's graphify skill directory is gitignored, one entry per agent root: `TestEveryGraphifySkillDirIsGitignored`. pi's agent gate is the `~/.pi` bind mount.

A new per-repo tool joins `opted_in` and the default tool list in `bin/toolbox-refresh`, `TestToolboxRefreshRunsTheRepoInstallersFromTheRepoRoot` and a `toolbox-refresh` block in `smoke-test.sh`. → [Repo Install Refresh](../../CONTEXT.md#repo-install-refresh)

## Shell and agent assets

- **Starship symbols are width-deterministic**: PUA, ASCII or unambiguous-narrow. → [prompt-glyph-width](../../docs/internals/shell-start.md#prompt-glyph-width)
- **`ENV SHELL=/bin/zsh` is load-bearing** and tracks the baked `toolbox` passwd shell, which `entrypoint.sh` re-points at the runtime UID. → [shell-env](../../docs/internals/shell-start.md#shell-in-the-image-env)
- **`ENV LANG=C.UTF-8`** in the final stage — `LANG` only, never `LC_ALL`. → [utf-8-locale](../../docs/internals/shell-start.md#utf-8-locale)
- **A herdr.app terminal gets the container env back from the main process** (oldest child of PID 1), not `tini`, in the block that opens `zshrc.sh`: gated on `HC_TERMINAL_ID`, once per terminal, `PATH` always imported, `TOOLBOX_RELOAD_MARKER` never. Held by `herdr.app terminal env` (import, `PATH` order, once per terminal, the gate) and the `herdr.app terminal env source` section (main process, PID 1 fallback, marker and identifier skips) of `smoke-test.sh`. There `toolbox-reload` and the update banner name `toolbox herdr`, never an old CLI: `toolbox-reload refuses in herdr terminal`, `toolbox-reload names the profile in herdr`, `update banner ready, herdr terminal`. → [herdr-terminal-env](../../docs/internals/shell-start.md#herdrapp-terminal-env)
- **`zshrc.sh` runs with `EXTENDED_GLOB` off and uses none of its syntax** (`#`/`##` repeats, `(#…)` flags): `TestZshrcUsesNoExtendedGlob`.
- **`zshrc.sh` sources Oh My Zsh under a `zsystem flock`** on `${ZSH_COMPDUMP}.flock` (`_zsh_compdump_lock_check`; `.lock` is OMZ's own directory), and goes on unlocked after a timeout or on an unwritable state mount. → [compdump-lock](../../docs/internals/shell-start.md#compdump-lock)
- **User config is `~/.toolbox-state/zshrc.d/*.zsh`**, sourced last with alias expansion off (`_zsh_user_rc_check`). → [user-config](../../docs/internals/shell-start.md#user-config-in-zshrcd)
- **Never write a Private Use Area glyph as a literal character in an image asset**, nor in an assertion about one — escape it. Held by the `managed statusline` and `baked starship symbols` blocks of `smoke-test.sh`. → [Blanked Glyph](../../CONTEXT.md#blanked-glyph), [glyph-escapes](../../docs/internals/shell-start.md#glyph-escapes-in-image-assets)
- **The statusline renders nothing another surface shows at the same moment**: `pr.*`, `permission_mode`, `workspace.repo.name`, `cwd` stay unrendered; the branch stays because no other surface shows it then. Removing a segment names the surface that took over. Held by the `managed statusline` block of `smoke-test.sh`. → [managed-statusline](../../docs/internals/shell-start.md#managed-statusline)
- **Agent roots have one owner**: scripts derive agent homes, gates, skill roots and the settings lock through `bin/agent-topology-lib.sh` (`TestAgentTopology*`). → [Agent Topology](../../CONTEXT.md#agent-topology)
- **A bundled agent is not a wired agent**: every `config.SupportedAgents` entry has an Atuin, a Herdr, a Worktrunk and an agent-guardrails adapter — Codex's built by the `gen-codex-config` stage into `/etc/codex/hooks.json` and checked there and in the smoke test by `bin/codex-hooks-check.sh` (`TestAgentWiringDeclaresEverySupportedAgent`); the Atuin adapters of Claude Code and pi are held by `atuin agent history for claude` / `for pi` in `smoke-test.sh`, and the marker command every Worktrunk adapter runs by `worktrunk activity marker`; a shared hooks file is written under its Agent Topology lock (`TestAgentTopologyOwnsCodexHooksLock`); the agent list belongs to [config.md](config.md). Persistent pi hooks gate on the `~/.pi` bind mount, and Herdr creates the child agent directory before installing. → [Agent Wiring](../../CONTEXT.md#agent-wiring)
- **Claude `settings.json` writers go through `toolbox_with_claude_settings_lock`**, Codex `hooks.json` writers through `toolbox_with_codex_hooks_lock`; skill files and pi files take neither. Held by `TestAgentTopologyOwnsClaudeSettingsLock`, `TestAgentTopologyOwnsCodexHooksLock` and `TestHerdrInitLocksClaudeSettings`; `TestInitDWiresPiEverywhereItWiresCodex` rejects a lock helper or `flock`, comments aside, in the `65-atuin.sh` paragraph that runs the pi install or in one calling a function that paragraph defines.
- **`25-codex.sh` alone removes hooks from Codex's `hooks.json`, and never moves a hook it keeps**: an emptied group stays as a placeholder while a later group holds a hook (`TestCodexInitKeepsLaterUserHooksInPlace`). → [Agent Wiring](../../CONTEXT.md#agent-wiring)
- **Agent guardrails are one Go binary from `guardrails/`, standard library only**, built by `fetch-guardrails` with `GOPROXY=off`; its docker check gates itself on a reachable daemon. Its push check is the only one that uses the network: it queries, by name, only a configured remote a pushed branch was published on, takes nothing from the command line but the directory, never prompts and stays within `lookupBudget` (`TestPushLookupTakesNothingFromTheCommandLine`, `TestPushLookupStaysWithinItsBudget`, `TestPushFollowsTheCurrentBranchAndConfiguration`, `TestFirstPushToAnEmptyRemotePasses`). Claude Code gets it from `init.d/37-agent-guardrails.sh`, Codex from `gen-codex-config` (held by `bin/codex-hooks-check.sh`), pi from `guardrails/agent-guardrails.ts` behind `bin/pi`: `TestBlocks*`, `TestDockerCheckFollowsDockerAccess`, `TestAgentGuardrailsInit*`, `TestAgentWiringDeclaresEverySupportedAgent`, `TestGuardrailsBinaryPathHasOneValue` (Agent Topology's `toolbox_guardrails_bin` is the one path), and the `agent guardrails` checks of `smoke-test.sh`. → [agent-guardrails](../../docs/internals/image-build.md#agent-guardrails)
- **An image-owned hook family is merged through `toolbox_merge_hook_groups`** (`bin/agent-topology-lib.sh`), which keeps its place and replaces an earlier image's.
- **An agent JSON file is rewritten through `toolbox_rewrite_json`** (`bin/agent-topology-lib.sh`), not a hand-rolled mktemp/jq/mv: `TestAgentTopologyRewritesJSONAtomically`.

## Local overlay

- **`~/.toolbox/Dockerfile` is a host-side overlay** (`internal/localimage` + `build.BuildOverlay`), RUN-only over the resolved base; baked tools go through `add-cli`. Its marker lives under the declared `plan.StateDir`, the sibling default only as no-state-mount fallback: `TestEnsureKeepsTheMarkerUnderTheGivenStateDir`, `TestEnsureRebuildsForASiblingsOverlay`, `TestEnsureStillGatesRebuildsWithNoStateDir`, `TestFallbackTracksTheDefaultStateMount`. → [local-overlay](../../docs/configuration.md#local-overlay-dockerfile), [overlay marker](../../docs/internals/image-build.md#local-overlay-marker)
