# Orca

Run [Orca](https://github.com/stablyai/orca)'s runtime inside toolbox, so the agents the Orca desktop app starts use the bundled CLIs, the isolated `~/.toolbox` credentials and the container boundary. The container that hosts it is the [Orca Shell](../CONTEXT.md#orca-shell): a [detached shell](../CONTEXT.md#detached-shell), one per host and [profile](commands.md#profiles). Why it is a command and not a recipe: [ADR 0023](adr/0023-orca-is-a-first-class-toolbox-command.md).

## Start and pair

Tell toolbox once which directory holds your repositories:

```yaml
# ~/.toolbox.yaml
orca_workspace: ~/src
```

Then start the runtime:

```sh
toolbox orca
```

The first start downloads `orca-server-linux-<arch>.tar.gz` from the [server version](#server-version)'s release, checks it against the release's `orca-server-sha256sums.txt`, and installs it. The command returns once the server is ready and the desktop app lists it (see [pairing](#pairing)). The runtime keeps running with no terminal open until you stop it.

`toolbox orca <abs-dir>` serves another directory, overriding `orca_workspace`, when it starts an Orca Shell; a running one keeps its own ([run it again](#run-it-again)). With neither, the command joins a running Orca Shell on its workspace ([run it again](#run-it-again)); with none running, it fails and names both. Either way the directory must exist and, symlinks resolved, must neither be your home (`~`, `~/`, its absolute path or a link to it) nor contain it (its parent directory, or `/`): the Orca Shell would otherwise mount the whole home.

### Server version

The server runs the same version as the Orca desktop app on your Mac, so the two always speak the same protocol. toolbox reads the app's `CFBundleShortVersionString` from `/Applications/Orca.app`; when the app is elsewhere, it finds it through Spotlight by its bundle identifier, `com.stablyai.orca`. After the desktop app updates itself, `toolbox orca stop` and `toolbox orca` bring the server to the new version.

`--version 1.4.262` overrides the app's version. It is required when there is no desktop app on this machine (on Linux toolbox does not look for one), or when the app is a release candidate: RC releases publish no server. With neither an app nor `--version`, the command joins a running Orca Shell at its version ([run it again](#run-it-again)); with none running, it fails before any container work and names both.

### Pairing

`toolbox orca` registers the runtime with the desktop app as the environment `toolbox` (`toolbox-<profile>` under a [profile](#profiles)). When the app already lists that environment for the server now running, it does nothing; when that environment points at the Orca Shell's address but was paired with another server (the data volume was recreated, so the server's runtime ID changed), it replaces it; an environment with that name pointing elsewhere is yours and is left alone; otherwise it asks the server in the Orca Shell for a pairing offer (`orca-ide pair --address 127.0.0.1`) and adds it with Orca's CLI:

```sh
orca environment add --name toolbox --pairing-code 'orca://pair?code=…'
```

The pairing code sits on that command line, visible in the process list for the few seconds the call runs: that is how Orca's CLI takes it.

toolbox uses the CLI bundled inside the app (`Orca.app/Contents/Resources/bin/orca`), else an `orca` on your `PATH`. With neither, it opens the `orca://pair` link (the app registers the scheme) and prints it; when the link does not open, it only prints it. Paste a printed link in Orca under **Settings → Remote Orca Servers → Add Server**. Without a CLI toolbox cannot tell whether the app already lists the runtime, so every start offers the link again.

`toolbox orca pair` forces a fresh pairing: it removes the environment and adds it again from a new offer. `toolbox orca` already does this when the environment points at the Orca Shell and the app and the server both report a runtime ID that differs; use `toolbox orca pair` when either does not, or when the app still cannot connect. With a profile: `toolbox orca pair --profile work`.

If an open desktop app does not show the new environment, restart it.

### Finding the workspace

The desktop app's **Browse host filesystem** dialog, which opens or creates a project on the `toolbox` environment, starts at the server's home, `/home/toolbox`. The Orca Shell links the workspace it serves there as `~/_workspace`, so it is the first entry: the dialog lists `_` names before the dot directories (`.agents`, `.cache`, …). The link is made at every start of the Orca Shell and follows its workspace. A file or directory of yours already at `~/_workspace` is left alone, and `toolbox orca` prints a warning naming it.

Open a **git** project through the link and Orca records its real path: `~/_workspace/github/app` becomes `/Users/<you>/src/github/app`, the same path as on your Mac. A **folder** project (not a git repository) is recorded under the path you chose, so choose it by its real path, for example by typing it in the dialog's path field. Otherwise Orca keeps `/home/toolbox/_workspace/…`, a path that exists only in the container.

## Open a terminal in it

```sh
toolbox orca shell
```

It attaches a terminal to the running Orca Shell, the agents' own workspace and tools; `exit` leaves Orca running. With no Orca Shell running it fails and tells you to start one with `toolbox orca`. Under `--profile` it keeps the `--share` set the Orca Shell was started with, so no `--share` is needed; a different one is refused until `toolbox orca stop`. A [session reload](session-reload.md) from that terminal re-enters `toolbox orca shell`, and the recreated Orca Shell starts the server again; if the desktop app loses it, `toolbox orca pair`. Ordinary `toolbox shell` sessions run alongside it.

## Run it again

A second `toolbox orca` on a running Orca Shell recreates nothing unless its image is behind (see [Image updates](#image-updates)). It says the Orca Shell is already running and at which version, prints the endpoint, and [pairs](#pairing) as a fresh start does. With no `dir` argument and no `orca_workspace`, the running Orca Shell's workspace stands in; with neither `--version` nor the desktop app, its version does. A `--version`, `dir` argument or `orca_workspace` that differs from the running Orca Shell's (a symlink resolving to its workspace does not) is not applied: it keeps serving its own version and tree, and the report says so (see [Stop](#stop)). Under `--profile` it also keeps the `--share` set it was started with, so no `--share` is needed; a different one is not applied, and the report names `toolbox orca stop`. An Orca Shell started before toolbox recorded the set takes `--share` as given. When that server has stopped, it fails and names the log instead of reporting a dead server as ready.

### Image updates

The Orca Shell has no terminal of its own, so nothing tells you about a new runtime image while it runs. `toolbox orca` is where you find out: when the running Orca Shell is behind, it offers to replace it (a [Detached Shell Refresh](../CONTEXT.md#detached-shell-refresh), [ADR 0026](adr/0026-a-running-herdr-core-shell-is-refreshed-on-offer.md)), as [`toolbox herdr`](herdr.md) does for its Shell. Behind means the local image store holds a newer image than the one the Orca Shell was created from (a pull another session made, or a local `toolbox build`), or the registry holds a newer one than the store.

Before asking, it lists what the replacement would end: an agent running in a terminal Orca opened, say. The Orca server itself and terminals with nothing running in them are not listed. With nothing listed the default answer is yes, otherwise no. The replacement is a fresh start: it runs the [server version](#server-version) and workspace this command resolved, and the offer names either above the question when it differs from the running one's (the desktop app updated itself, or a `dir` argument or `orca_workspace` names another tree). It keeps the running Orca Shell's `--share` set, as a join does. `toolbox orca` then waits for the new server, not the one it replaced, and [pairs](#pairing) as a fresh start does. A decline keeps the running Orca Shell as it is.

Without a terminal (a script) there is no offer. `pull: never` and `TOOLBOX_NO_UPDATE_CHECK` skip the registry check only: a newer image in the local store is still offered. `toolbox orca shell` never offers.

## Stop

```sh
toolbox orca stop
```

It removes the Orca Shell, and succeeds quietly when there is none, so scripts can call it unconditionally. `toolbox stop --all` removes it too, and `toolbox list` shows it marked `(detached)`.

To change the server version, stop first: a second `toolbox orca` joins the running Orca Shell, leaves its version as it is, and says so. An accepted [image update](#image-updates) is the exception: the replacement runs the version you asked for.

## Profiles

`toolbox orca --profile work` starts a separate Orca Shell, `toolbox-orca-work`, with the profile's own credentials and its own Orca data (pairing identity, paired devices) on the volume `toolbox-orca-data-work`. `toolbox orca stop --profile work` stops it. A profile name shaped like eight hex characters is refused, because it would collide with a workspace container's name.

All Orca Shells publish the same host port, so only one runs at a time.

## Port and log

The runtime listens on host `127.0.0.1:6768` only; nothing outside your machine reaches it. When another container already publishes the port, the start fails before any container work and names the holder; when a process outside Docker holds it, the start fails naming the port.

Orca's data lives on a Docker volume, `toolbox-orca-data` (`toolbox-orca-data-<profile>` with a profile, the profile name lowercased with other characters turned into `-`, as in the container name), mounted at `~/.orca-data` in the Orca Shell. A volume rather than a host directory because Orca keeps Unix sockets there, which Docker Desktop's host file sharing cannot hold. `toolbox orca stop` keeps the volume, so the pairing survives a restart. Inside it:

- `server/<version>/` — the cached server, and `server/current`, the one that runs. Installing a version removes the cached versions older than it, so upgrades leave one server; after a downgrade the newer version stays cached for the next upgrade. A checksum mismatch leaves `current` where it was.

The server log, `serve.log`, is the only Orca file on the state mount, where toolbox reads it: `~/.toolbox/toolbox/state/orca/serve.log` on the host (under `~/.toolbox/profiles/<name>/` with a profile, or your `mounts_root`). It holds what the installer and the server printed, with a `toolbox: orca: server stopped with status <n>` line when a start ends. When `toolbox orca` times out waiting for the server, the error names this file; the Orca Shell keeps running so you can read it. A crashed server is not restarted: `toolbox orca stop`, then start again.

## Offline

Each start downloads the requested version unless it is already cached. When the download fails:

- **A version is cached**: the newest cached version starts, and `toolbox orca` prints a warning naming the version you asked for and the one that runs. A desktop app at another version may refuse to pair or misbehave; once online, `toolbox orca stop` and start again to install the matching version.
- **Nothing is cached**: `toolbox orca` fails with the installer's reason, and removes the Orca Shell, so no container is left running without a server. Connect and start again.

A checksum mismatch never falls back: it fails the same way as an empty cache, as does any other failure before the server reports ready. A server that was ready and then stopped leaves the Orca Shell up, its log saying why.

## What Orca changes in your toolbox config

Orca's runtime writes into the agent config every toolbox shell shares under `~/.toolbox` (or your profile's root), not only into the Orca Shell:

- **Agent hooks** merged into the Claude Code, Codex, Gemini and Antigravity config. They report to Orca and do nothing outside it.
- **Codex hooks marked trusted** in Codex's config.
- **A Claude Code keybinding**, `ctrl+alt+g`, in `~/.claude/keybindings.json`.
- **Credentials stored unencrypted** under Orca's data directory: the headless server has no keyring.

To undo them, stop the Orca Shell, then remove the Orca entries from `~/.toolbox/.claude/settings.json` and `~/.toolbox/.claude/keybindings.json`, the Codex, Gemini and Antigravity hook config under `~/.toolbox`, and run `docker volume rm toolbox-orca-data` (`toolbox-orca-data-<profile>` per profile) to drop Orca's data and credentials.

`~/.toolbox/toolbox/state/orca` (and the same directory under `~/.toolbox/profiles/<name>/` for each profile, or under your `mounts_root`) should hold only `serve.log`. Anything else there (`server/`, Orca's old identity and its unencrypted credentials) is left from a toolbox that kept Orca's data on the state mount: stop the Orca Shell and delete the whole directory. An Orca Shell created by that toolbox keeps using the old directory until `toolbox orca stop` and `toolbox orca`; the desktop app then pairs again, since nothing is migrated to the volume.

## Orca's skills

Orca ships agent skills (`orca-cli`, `orchestration`, …) that teach an agent to drive Orca through its CLI. At every start, before the server is served, the Orca Shell installs the whole bundle that server ships, with Orca's own installer and its `universal` target (`orca-ide skills install --all --agent universal`). The skills land in the container's own `~/.agents/skills`, where Codex and pi find them, in an Orca pane and in a `toolbox orca shell` terminal alike. No other toolbox shell sees them, and nothing is left behind when the Orca Shell goes. ([ADR 0028](adr/0028-orca-skills-live-in-the-orca-shell.md))

Claude Code reads them from a directory of their own in the container's home, `~/.orca-skills`, under no bind mount: the Orca Shell copies the bundle there as `~/.orca-skills/.claude/skills/<name>`, rewritten whole at each start, so a skill a newer bundle drops is gone. In an Orca pane (`ORCA_PANE_KEY` set) the `claude` wrapper passes it as `--add-dir=$HOME/.orca-skills`, first and in one argument, whenever `.claude/skills` is there; otherwise Claude starts as it would without Orca. Claude in a plain toolbox shell or a `toolbox orca shell` terminal does not see them: the `orca` CLI is not on `PATH` there.

- **They match the server that runs**: offline, the cached version that starts installs its own skills.
- **Managed settings**: `--add-dir` is not among the flags `disableSideloadFlags` refuses (`--plugin-dir`, `--plugin-url`, `--agents`, `--mcp-config`), so Claude still starts under it. `strictPluginOnlyCustomization` locking `skills` does stop skills from `--add-dir` directories loading, and Claude then runs without them. `--add-dir` also gives Claude read and edit access to `~/.orca-skills`.
- **Your own arguments pass through**: the wrapper only adds its `--add-dir`; your `--add-dir` and `--plugin-dir` arguments are left as you gave them (bar Orca's own `orca-agent-view`, [below](#claude-code-and-orcas-agent-view-plugin)).
- **The shared Claude config is never written**: the `universal` target creates no links into `~/.claude/skills`. Running `orca skills install` by hand in the Orca Shell would link them there, where they dangle in every other shell.
- **A failed install or copy does not stop Orca**: `toolbox orca` prints the `warning:` line from `serve.log`, and agents run without the skills (or, after a failed copy, Claude without some of them).

## Claude Code and Orca's agent-view plugin

Orca starts Claude Code in every pane with its `orca-agent-view` plugin sideloaded through `--plugin-dir` and `CLAUDE_CODE_PLUGIN_DIRS`. Under Claude Code managed settings with `disableSideloadFlags`, Claude Code refuses those flags and does not start. Orca's own switch (**Settings → Agents → Claude subagent navigation**) does not reach a remote server: the server keeps its own copy of the setting ([stablyai/orca#26935](https://github.com/stablyai/orca/issues/26935)).

So in an Orca pane toolbox's `claude` wrapper drops that plugin, and only that one: the `--plugin-dir` pointing at a directory named `orca-agent-view` and its entry in `CLAUDE_CODE_PLUGIN_DIRS`. Your own `--plugin-dir` values pass through, and outside an Orca pane nothing changes. The cost is Orca's subagent navigation: the `ctrl+alt+g` keybinding does nothing.

To get navigation back, an organisation publishes the `orca-agent-view` plugin in a marketplace its `strictKnownMarketplaces` allows and enables it in its managed `enabledPlugins`; Claude Code then loads it without a sideload flag. The filter goes away once Orca honours the setting on remote servers or ships the plugin through a marketplace.

## Troubleshooting

- A forgotten Orca Shell, or a container that keeps running with no terminal: [a shell stays in `toolbox list`](troubleshooting.md#a-shell-stays-in-toolbox-list-after-every-terminal-closed).
- `container toolbox-orca exists and is not detached`: [the not-detached refusal](troubleshooting.md#exists-and-is-not-detached-run-toolbox-stop--first).
- `orca: no server started` (a `fatal:` line in `serve.log`): [the Orca server does not start](troubleshooting.md#the-orca-server-does-not-start).
- `pairing is unavailable`: [Orca pairing is unavailable](troubleshooting.md#orca-pairing-is-unavailable).
- `toolbox: orca: warning: could not install the Orca skills …` or `… could not copy the Orca skills …`: the server runs, but agents in Orca panes lack the skills (after a failed copy, Claude lacks some of them). The installer's own output is in `serve.log` just above the warning; `toolbox orca stop` then `toolbox orca` tries again. See [Orca's skills](#orcas-skills).
