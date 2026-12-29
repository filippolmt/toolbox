# Documentation index

Canonical section-level map of every guide. **Renaming a heading breaks inbound
links — update this map (and run `make check-links`) when adding or renaming
sections.** Every `##` of a linked guide needs an entry
(`TestDocsMapListsEveryGuideSection`); `###` entries are an editorial choice.

| Guide | Type | Covers |
|-------|------|--------|
| [commands.md](commands.md) | reference | Every CLI command, flag, and subcommand |
| [configuration.md](configuration.md) | reference | All `.toolbox.yaml` keys, loading order, `TOOLBOX_*` env |
| [mounts.md](mounts.md) | reference | Credential isolation, mount merge, `mounts_root`, profiles, startup hooks |
| [shells.md](shells.md) | how-to | Named shells / multiple workspaces |
| [bridge.md](bridge.md) | explanation | Host daemon for browser / editor / proximo / host-terminal forwarding; Claude in Chrome, which bypasses it |
| [proximo.md](proximo.md) | explanation | `.test` apps + CA trust inside the container |
| [session-reload.md](session-reload.md) | explanation | `toolbox-reload`: background prefetch, the in-shell banner, and moving a live session onto a newer image |
| [worktrunk.md](worktrunk.md) | how-to | Parallel agents in one toolbox with the bundled Worktrunk (`wt`) |
| [orca.md](orca.md) | how-to | Orca's runtime in a detached Orca Shell: start, pair, a terminal in it, stop, profiles, port, log, offline, side effects, the dropped Claude Code plugin |
| [herdr.md](herdr.md) | how-to | The Herdr desktop app's agents in a detached Herdr Core Shell: start, terminal, run again, stop, profiles, agents on the host, trust boundary, recreate, removing the machine |
| [mobile.md](mobile.md) | how-to | Android builds in the toolbox on the host's devices; iOS on the host |
| [serial-devices.md](serial-devices.md) | how-to | USB serial boards (ESP32, …) on the host, reached from the container over RFC 2217 |
| [troubleshooting.md](troubleshooting.md) | how-to | Failure modes: symptom → fix |
| [internals/](#internals) | explanation | Maintainer-only material |

## commands.md

- [Global flag: `--config`](commands.md#global-flag---config)
- [Output](commands.md#output)
- [toolbox shell](commands.md#toolbox-shell) — [Profiles](commands.md#profiles) · [Publishing ports](commands.md#publishing-ports) · [Loopback bridge](commands.md#loopback-bridge) · [`--oauth` presets](commands.md#--oauth-presets)
- [toolbox list](commands.md#toolbox-list)
- [toolbox orca](commands.md#toolbox-orca)
- [toolbox herdr](commands.md#toolbox-herdr)
- [toolbox stop](commands.md#toolbox-stop) — [Containers started from inside a shell](commands.md#containers-started-from-inside-a-shell)
- [toolbox build](commands.md#toolbox-build)
- [toolbox version](commands.md#toolbox-version)
- [toolbox init](commands.md#toolbox-init)
- [toolbox config](commands.md#toolbox-config) — [config provenance & doctor](commands.md#config-provenance--doctor), [config ui](commands.md#config-ui)
- [toolbox mounts](commands.md#toolbox-mounts)
- [toolbox shells](commands.md#toolbox-shells)
- [toolbox bridge](commands.md#toolbox-bridge)
- [toolbox completion](commands.md#toolbox-completion)
- [--where targeting](commands.md#--where-targeting)
- [dry runs](commands.md#dry-runs)

## configuration.md

- [Getting started](configuration.md#getting-started)
- [Loading order](configuration.md#loading-order)
- [Key reference](configuration.md#key-reference)
- [shell](configuration.md#shell)
- [host_terminal_relay](configuration.md#host_terminal_relay)
- [managed_statusline](configuration.md#managed_statusline)
- [peer_messaging](configuration.md#peer_messaging)
- [image_reclaim](configuration.md#image_reclaim)
- [inherit-host-auth](configuration.md#inherit-host-auth)
- [Image selection](configuration.md#image-selection)
- [browser_bridge (deprecated)](configuration.md#browser_bridge-deprecated)
- [env: passthrough](configuration.md#env-passthrough)
- [Retired keys](configuration.md#retired-keys)
- [TOOLBOX_* environment variables](configuration.md#toolbox_-environment-variables)

## mounts.md

- [Auth isolation under ~/.toolbox/](mounts.md#auth-isolation-under-toolbox)
- [Restoring personal agent config from dotfiles](mounts.md#restoring-personal-agent-config-from-dotfiles)
- [SSH host-key trust (git over SSH)](mounts.md#ssh-host-key-trust-git-over-ssh)
- [mounts: merge semantics](mounts.md#mounts-merge-semantics) — [Source paths](mounts.md#source-paths)
- [mounts_root retarget](mounts.md#mounts_root-retarget)
- [Profiles](mounts.md#profiles)
- [Persisting a user-installed tool's state](mounts.md#persisting-a-user-installed-tools-state)
- [Startup hooks](mounts.md#startup-hooks) — [Per-repo startup hooks](mounts.md#per-repo-startup-hooks)
- [Shell customisation](mounts.md#shell-customisation)
- [CA certificate trust](mounts.md#ca-certificate-trust)
- [Docker volumes](mounts.md#docker-volumes)
- [mounts CLI](mounts.md#mounts-cli)

## shells.md

- [Targeting: toolbox shell [name|dir]](shells.md#targeting-toolbox-shell-namedir)
- [The shells: block](shells.md#the-shells-block)
- [Env overlays](shells.md#env-overlays)
- [Managing entries: toolbox shells](shells.md#managing-entries-toolbox-shells)
- [Bootstrap shorthand: shell --create](shells.md#bootstrap-shorthand-shell---create)

## bridge.md

- [Quick start](bridge.md#quick-start)
- [Architecture](bridge.md#architecture) — [Transport](bridge.md#transport) · [State directory](bridge.md#state-directory)
- [Install topology](bridge.md#install-topology)
- [Security boundary](bridge.md#security-boundary)
- [Editor shims](bridge.md#editor-shims)
- [Git credentials](bridge.md#git-credentials)
- [Agent sounds](bridge.md#agent-sounds)
- [Host terminals](bridge.md#host-terminals)
- [Mount gating](bridge.md#mount-gating)
- [Uninstall surface](bridge.md#uninstall-surface)
- [Claude in Chrome](bridge.md#claude-in-chrome)
- [Troubleshooting](bridge.md#troubleshooting)

## proximo.md

- [Why .test is unreachable from a sibling container](proximo.md#why-test-is-unreachable-from-a-sibling-container)
- [Enablement is auto-detected (tri-state proximo)](proximo.md#enablement-is-auto-detected-tri-state-proximo)
- [The host-side ingredients](proximo.md#the-host-side-ingredients)
- [Trust establishment (entrypoint, self-gated on the mount)](proximo.md#trust-establishment-entrypoint-self-gated-on-the-mount)
- [Lifecycle from inside the container (bridge shim)](proximo.md#lifecycle-from-inside-the-container-bridge-shim)
- [Boundaries and caveats](proximo.md#boundaries-and-caveats)

## session-reload.md

- [What you see](session-reload.md#what-you-see)
- [toolbox-reload](session-reload.md#toolbox-reload) — [What happens, in order](session-reload.md#what-happens-in-order) · [What survives, and what dies](session-reload.md#what-survives-and-what-dies) · [Your session](session-reload.md#your-session) · [Peer sessions and the anchor](session-reload.md#peer-sessions-and-the-anchor) · [Version skew](session-reload.md#version-skew)
- [How the prefetch works](session-reload.md#how-the-prefetch-works)
- [Cache and TTL](session-reload.md#cache-and-ttl)
- [Opt out](session-reload.md#opt-out)
- [What the prefetch changes about metered connections](session-reload.md#what-the-prefetch-changes-about-metered-connections)

## worktrunk.md

- [The workflow](worktrunk.md#the-workflow)
- [Layout](worktrunk.md#layout)
- [Shell integration](worktrunk.md#shell-integration)
- [State that persists](worktrunk.md#state-that-persists)
- [What the image configures](worktrunk.md#what-the-image-configures)
- [Agent integration](worktrunk.md#agent-integration)
- [Sharing one container](worktrunk.md#sharing-one-container)
- [Migrating from toolbox worktree](worktrunk.md#migrating-from-toolbox-worktree)

## orca.md

- [Start and pair](orca.md#start-and-pair)
- [Open a terminal in it](orca.md#open-a-terminal-in-it)
- [Run it again](orca.md#run-it-again)
- [Stop](orca.md#stop)
- [Profiles](orca.md#profiles)
- [Port and log](orca.md#port-and-log)
- [Offline](orca.md#offline)
- [What Orca changes in your toolbox config](orca.md#what-orca-changes-in-your-toolbox-config)
- [Orca's skills](orca.md#orcas-skills)
- [Claude Code and Orca's agent-view plugin](orca.md#claude-code-and-orcas-agent-view-plugin)
- [Troubleshooting](orca.md#troubleshooting)

## herdr.md

- [Start](herdr.md#start)
- [Open a terminal in it](herdr.md#open-a-terminal-in-it)
- [Run it again](herdr.md#run-it-again)
- [Stop](herdr.md#stop)
- [Profiles](herdr.md#profiles)
- [Agents on the host](herdr.md#agents-on-the-host) — [Before you start](herdr.md#before-you-start) · [From the host to the toolbox](herdr.md#from-the-host-to-the-toolbox) · [From the toolbox to the host](herdr.md#from-the-toolbox-to-the-host) · [Ask your agents to do it](herdr.md#ask-your-agents-to-do-it) · [Turn it off](herdr.md#turn-it-off)
- [Trust boundary](herdr.md#trust-boundary)
- [Recreate](herdr.md#recreate)
- [Remove the machine](herdr.md#remove-the-machine)
- [Where the state lives](herdr.md#where-the-state-lives)

## mobile.md

- [Prerequisites](mobile.md#prerequisites) — [Rosetta](mobile.md#apple-silicon-turn-on-rosetta-in-docker-desktop) · [The host's adb server](mobile.md#the-hosts-adb-server)
- [Installing the SDK](mobile.md#installing-the-sdk)
- [Building and running](mobile.md#building-and-running)
- [Security](mobile.md#security)
- [iOS](mobile.md#ios)
- [Disk](mobile.md#disk)
- [Troubleshooting](mobile.md#troubleshooting)

## serial-devices.md

- [Why `--device` does not work](serial-devices.md#why---device-does-not-work)
- [The host's RFC 2217 server](serial-devices.md#the-hosts-rfc-2217-server)
- [Using it from the container](serial-devices.md#using-it-from-the-container)
- [Boards that reset on connect](serial-devices.md#boards-that-reset-on-connect)
- [Security](serial-devices.md#security)

## troubleshooting.md

- [Config or port edits don't take effect](troubleshooting.md#config-or-port-edits-dont-take-effect)
- [A shell stays in `toolbox list` after every terminal closed](troubleshooting.md#a-shell-stays-in-toolbox-list-after-every-terminal-closed)
- ["exists and is not detached: run toolbox stop … first"](troubleshooting.md#exists-and-is-not-detached-run-toolbox-stop--first)
- [Port already in use on the host](troubleshooting.md#port-already-in-use-on-the-host)
- ["failed to connect to the docker API at unix:///var/run/docker.sock"](troubleshooting.md#failed-to-connect-to-the-docker-api-at-unixvarrundockersock)
- ["unknown mount name" at startup](troubleshooting.md#unknown-mount-name-at-startup)
- [npx reports `ECOMPROMISED` or `Lock compromised`](troubleshooting.md#npx-reports-ecompromised-or-lock-compromised)
- [Nerd Font placeholders in the prompt](troubleshooting.md#nerd-font-placeholders-in-the-prompt)
- [xdg-open, code, or OAuth login does nothing](troubleshooting.md#xdg-open-code-or-oauth-login-does-nothing)
- [herdr plays no sound when an agent finishes](troubleshooting.md#herdr-plays-no-sound-when-an-agent-finishes)
- [herdr opens in /home/toolbox instead of the workspace](troubleshooting.md#herdr-opens-in-hometoolbox-instead-of-the-workspace)
- [Stale local branches pile up after merges](troubleshooting.md#stale-local-branches-pile-up-after-merges)
- [`git push` is refused for a change under `.github/workflows/`](troubleshooting.md#git-push-is-refused-for-a-change-under-githubworkflows)
- [An agent command is blocked by the agent guardrails](troubleshooting.md#an-agent-command-is-blocked-by-the-agent-guardrails)
- [A repo's graphify, codegraph or playwright-cli setup is out of date](troubleshooting.md#a-repos-graphify-codegraph-or-playwright-cli-setup-is-out-of-date)
- [impeccable finds no browser, or its URL scan times out](troubleshooting.md#impeccable-finds-no-browser-or-its-url-scan-times-out)
- [A commit made from the host fails with "`pre-commit` not found"](troubleshooting.md#a-commit-made-from-the-host-fails-with-pre-commit-not-found)
- [A new .test app is unreachable from the container](troubleshooting.md#a-new-test-app-is-unreachable-from-the-container)
- ["manifest unknown" with a registry mirror](troubleshooting.md#manifest-unknown-with-a-registry-mirror)
- [herdr reopens in the wrong directory](troubleshooting.md#herdr-reopens-in-the-wrong-directory)
- [A herdr agent integration disappears or goes stale](troubleshooting.md#a-herdr-agent-integration-disappears-or-goes-stale)
- [The Orca server does not start](troubleshooting.md#the-orca-server-does-not-start)
- [The Orca server stops with EINVAL on a socket](troubleshooting.md#the-orca-server-stops-with-einval-on-a-socket)
- [`hc-host` refuses or cannot reach the host](troubleshooting.md#hc-host-refuses-or-cannot-reach-the-host)
- [herdr-core cannot start: Permission denied](troubleshooting.md#herdr-core-cannot-start-permission-denied)
- [Orca pairing is unavailable](troubleshooting.md#orca-pairing-is-unavailable)

## Internals

Maintainer-only material — build mechanics, boot plumbing, privacy lockdown,
host-CLI primitives, the static-analysis and coverage gates.

### [internals/image-build.md](internals/image-build.md)

- [Build layout: parallel fetch stages + an empty tail](internals/image-build.md#build-layout-parallel-fetch-stages--an-empty-tail)
- [Host UID mapping](internals/image-build.md#host-uid-mapping)
- [SSH host-key trust](internals/image-build.md#ssh-host-key-trust)
- [Agent instructions](internals/image-build.md#agent-instructions)
- [Agent guardrails](internals/image-build.md#agent-guardrails)
- [Passwordless sudo](internals/image-build.md#passwordless-sudo)
- [Docker CLI checksum](internals/image-build.md#docker-cli-checksum)
- [Tool version pinning](internals/image-build.md#tool-version-pinning)
- [`~/.local/bin` on PATH](internals/image-build.md#localbin-on-path)
- [Homebrew](internals/image-build.md#homebrew)
- [Updatable checkouts](internals/image-build.md#updatable-checkouts)
- [System git settings](internals/image-build.md#system-git-settings)
- [DO_NOT_TRACK + claude wrapper](internals/image-build.md#do_not_track--claude-wrapper)
- [Claude progress summaries left on](internals/image-build.md#claude-progress-summaries-left-on)
- [codegraph optional-locks wrapper](internals/image-build.md#codegraph-optional-locks-wrapper)
- [Playwright Chromium wrapper](internals/image-build.md#playwright-chromium-wrapper)
- [Two Docker version streams](internals/image-build.md#two-docker-version-streams)
- [Go version single source of truth](internals/image-build.md#go-version-single-source-of-truth)
- [Tools removal](internals/image-build.md#tools-removal)
- [Node package weight prune](internals/image-build.md#node-package-weight-prune)
- [Local overlay marker](internals/image-build.md#local-overlay-marker)
- [Renovate automerge](internals/image-build.md#renovate-automerge)

### [internals/container-lifecycle.md](internals/container-lifecycle.md)

- [Image selection mechanics](internals/container-lifecycle.md#image-selection-mechanics)
- [Codex nested sandbox](internals/container-lifecycle.md#codex-nested-sandbox)
- [Container teardown](internals/container-lifecycle.md#container-teardown)
- [Session reload teardown](internals/container-lifecycle.md#session-reload-teardown)
- [Image reclamation](internals/container-lifecycle.md#image-reclamation)
- [Peer anchor reaping](internals/container-lifecycle.md#peer-anchor-reaping)

### [internals/shell-start.md](internals/shell-start.md)

- [Prompt glyph width](internals/shell-start.md#prompt-glyph-width)
- [Glyph escapes in image assets](internals/shell-start.md#glyph-escapes-in-image-assets)
- [Prompt module toggles](internals/shell-start.md#prompt-module-toggles)
- [UTF-8 locale](internals/shell-start.md#utf-8-locale)
- [SHELL in the image env](internals/shell-start.md#shell-in-the-image-env)
- [herdr.app terminal env](internals/shell-start.md#herdrapp-terminal-env)
- [User config in zshrc.d](internals/shell-start.md#user-config-in-zshrcd)
- [Compdump lock](internals/shell-start.md#compdump-lock)
- [Managed statusline](internals/shell-start.md#managed-statusline)
- [MCP plugin auto-build](internals/shell-start.md#mcp-plugin-auto-build)
- [Playwright browser cache sync](internals/shell-start.md#playwright-browser-cache-sync)
- [cf Cloudflare CLI skill auto-install](internals/shell-start.md#cf-cloudflare-cli-skill-auto-install)
- [Per-repo code-graph skills: graphify and codegraph](internals/shell-start.md#per-repo-code-graph-skills-graphify-and-codegraph)
- [Per-repo playwright-cli skill](internals/shell-start.md#per-repo-playwright-cli-skill)
- [Skill discovery paths diverge between Claude and the other agents](internals/shell-start.md#skill-discovery-paths-diverge-between-claude-and-the-other-agents)
- [herdr session per workspace](internals/shell-start.md#herdr-session-per-workspace)
- [Forge CLI credential helpers (Credential Owners)](internals/shell-start.md#forge-cli-credential-helpers-credential-owners)
- [GitLab git credential helper (glab)](internals/shell-start.md#gitlab-git-credential-helper-glab)
- [git index stat checks on a Host Share](internals/shell-start.md#git-index-stat-checks-on-a-host-share)
- [git safe.directory ("dubious ownership")](internals/shell-start.md#git-safedirectory-dubious-ownership)

### [internals/privacy.md](internals/privacy.md)

- [Claude Code env-var matrix](internals/privacy.md#claude-code-env-var-matrix)

### [internals/host-cli.md](internals/host-cli.md)

- [Shared fs primitives](internals/host-cli.md#shared-fs-primitives)
- [The host as a declared input](internals/host-cli.md#the-host-as-a-declared-input)

### [internals/sonarqube.md](internals/sonarqube.md)

- [Private project, public repo](internals/sonarqube.md#private-project-public-repo)
- [The two coverage denominators](internals/sonarqube.md#the-two-coverage-denominators)
- [Issues on a PR merged while the server was off](internals/sonarqube.md#issues-on-a-pr-merged-while-the-server-was-off)
- [Where the gate is read](internals/sonarqube.md#where-the-gate-is-read)
- [Cognitive Complexity is off for test files](internals/sonarqube.md#cognitive-complexity-is-off-for-test-files)
- [Baseline: the 56 → 0 sweep](internals/sonarqube.md#baseline-the-56--0-sweep)
