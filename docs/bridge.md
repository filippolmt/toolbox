# Bridge

A per-user host daemon that forwards in-container URL opens (`xdg-open`, `$BROWSER`, OAuth redirects) to the host's real browser, editor opens (`code`/`codium`) to the host's VS Code / VSCodium, `proximo up|down|status|errors|skill|doctor|update|version` (arguments included) to the host proximo binary, herdr's agent-state chimes to the host's audio output, and `hc-host` calls from the Herdr Core Shell to the host's herdr-core ([Host terminals](#host-terminals)). Opt-in: nothing runs on the host until `toolbox bridge install`. Driving the host browser from an agent is a different channel — see [Claude in Chrome](#claude-in-chrome).

## Quick start

```bash
toolbox bridge install     # generate token, write LaunchAgent/systemd unit, start daemon
toolbox bridge status      # show install state, port, daemon liveness
toolbox bridge uninstall   # stop daemon, remove unit + token
```

Run them as yourself — **never under `sudo`**. Both supervisors are per-user (a LaunchAgent in the calling user's GUI domain, a systemd unit on their user bus) and root has neither, so a `sudo` install used to write the plist/unit and a root-owned token into whatever `HOME` sudo handed it and only then die inside `launchctl` (`Bootstrap failed: 125: Domain does not support specified action`) or `systemctl` (`Failed to connect to bus`), leaving state every later non-sudo run tripped over. `install` and `uninstall` now refuse up front when the effective uid is 0 (`bridge.EnsureUserContext`), naming `$SUDO_USER` as the account to re-run as.

The `bridge:` config key (default on) controls whether the container gets the bridge mounts at all — see [mount gating](#mount-gating).

## Architecture

The container has no display server. CLIs inside `toolbox shell` that invoke `xdg-open <url>`, set `$BROWSER`, or expect an OAuth redirect to land somewhere clickable have no fallback by default. The bridge plumbs URL opens out to the host's real browser; the same channel carries editor opens (`code .`, `codium <file>`) to the host's VS Code / VSCodium, and herdr's agent chimes to the host's audio output — the container has no player for those either:

```
container                                          host
─────────                                          ────
xdg-open <url>                                     toolbox bridge daemon
code/codium <path>                                   │ listens on 127.0.0.1:<port>
paplay <file>  (herdr probes for it)                 │ + (Linux) unix run/bridge.sock
  └─ wrappers at tail of Dockerfile                  │ (port + token read from
       │  read /home/toolbox/.toolbox/bridge/        │  ~/.toolbox/toolbox/bridge/)
       │  {port,token} (RO bind-mount)               │
       ├─ POST /open   { "url": … }                  ├─ open / xdg-open <url>
       ├─ POST /edit   { "editor": …, "path": … }    ├─ code / codium <path>
       └─ POST /sound  { "name": …, "data": … }      └─ afplay / probed player
            (all three: Authorization: Bearer <token>)
```

### Transport

`bridge_post` in `bridge-lib.sh` tries the daemon's unix socket first (`/home/toolbox/.toolbox/bridge/run/bridge.sock`, present when the host daemon is a Linux build) and falls back to TCP `http://host.docker.internal:<port>` when the socket is absent or the connect dies (curl status `000`). The fallback fires **only** on `000`: a real HTTP status (even 4xx/5xx) is never retried, or a flaky socket would double-exec `/proximo` on the host.

Why two transports: the TCP listener binds `127.0.0.1` only. On macOS that works — Docker Desktop's vpnkit proxies `host.docker.internal` connections from the host loopback. On native Linux (docker-ce) `host.docker.internal:host-gateway` resolves to the docker0 gateway IP (e.g. `172.17.0.1`), where nothing listens — connection refused, bridge unreachable. The unix socket (bound by `bindUnixListener` in `internal/bridge/socket_linux.go`, GOOS-gated like the agents) sidesteps routing entirely: the container reaches it through the `bridge-run` RW bind mount. Docker Desktop cannot share host unix sockets with containers (`docker.sock` is special-cased), so macOS has no unix listener and Docker Desktop on Linux falls through `000` to TCP, which works there via vpnkit.

Version-skew matrix:

| Host CLI | Image | Runtime | Result |
|---|---|---|---|
| new | new | docker-ce Linux | unix socket (the fix) |
| new | pre-socket | docker-ce Linux | TCP-only shim → still unreachable (as before the fix; pull the image) |
| pre-socket | new | any | no `run/` mount → `-S` false → TCP, identical to before |
| new | new | Docker Desktop (macOS or Linux) | socket absent/untraversable → `000` → TCP via vpnkit → works |

The container-side wrappers are installed at the tail of `internal/build/assets/Dockerfile` (after the `COPY init.d/` step): `xdg-open` shadows `/usr/local/bin/xdg-open` and its synonyms (`sensible-browser`, `gnome-open`, `x-www-browser`, `www-browser`, `open`); `code` ships with `codium` as a symlink (editor inferred from `basename $0`). `ENV BROWSER=xdg-open` lets tools that honour `$BROWSER` route through the same wrapper.

### State directory

State lives in `~/.toolbox/toolbox/bridge/` (`HostDir` in `internal/bridge/paths.go`), mounted **read-only** into the container at `/home/toolbox/.toolbox/bridge` (`ContainerDir`) — except the `run/` subdir, which carries the unix socket and gets its own **RW** nested mount (`bridge-run`; `connect()` on a socket inside a RO mount fails with EROFS). Four files plus the socket dir: `token` (bearer secret, generated at install), `port` (chosen at daemon start, written even when the socket transport is active — the TCP fallback and `bridge_ready` need it), `pid`, `log`, `run/bridge.sock`. The dir is mode `0700`; the bind keeps the container from rotating either secret. `~/.toolbox/toolbox/` is the toolbox-own namespace (state lives next to `state/`, home of the pull cache): the `~/.toolbox` root is reserved for per-app config/credential dirs, so a future app can never collide with toolbox-own state. The bridge dir is deliberately a sibling of `state/`, not inside it — `state/` is rw-mounted wholesale into the container and the token must stay read-only. `toolbox shell` migrates a pre-namespace `~/.toolbox/state` onto `~/.toolbox/toolbox/state` once, best-effort (`mountplan.MigrateLegacyToolboxState`).

## Install topology

Per-host supervisor differs by platform — implementation in `internal/bridge/agent_darwin.go` and `agent_linux.go`:

| Host | Unit | Registered via |
|------|------|----------------|
| macOS | `~/Library/LaunchAgents/com.filippolmt.toolbox.bridge.plist` | `launchctl bootstrap gui/<uid>` |
| Linux | `~/.config/systemd/user/toolbox-bridge.service` | `systemctl --user daemon-reload && enable --now` |

Both run the same hidden subcommand `toolbox bridge daemon` in the foreground; the supervisor handles restart-on-crash and login-time start. `toolbox bridge install` writes the unit + token then triggers the bootstrap; `uninstall` reverses both steps. Install/uninstall also retire the pre-rename `browser-bridge` era artifacts: the `com.filippolmt.toolbox.browser` LaunchAgent / `toolbox-browser.service` unit is stopped and removed, and `install` renames a `~/.toolbox/browser` state dir onto the new location (token preserved, so running containers keep authenticating). Stale leftovers go too: the old macOS log file (`toolbox-browser.log`) and any legacy dir recreated by an old binary's CreateIfMissing mount are deleted on the next install / shell start. The `browser-bridge` CLI spelling survives as a deprecated cobra alias — installed units keep invoking it until the user reruns `toolbox bridge install`; drop it only in a major release. Anything else (status reads, log inspection) is read-only on the state dir.

### Refresh after an update

The supervisor restarts the daemon only on a crash or at login, so updating the binary (`brew upgrade`, a rebuilt checkout, a new release) leaves the old daemon running, and routes added since answer 404. Every command that starts a [session](../CONTEXT.md#session-intent) closes that gap when the bridge is installed: it reads the executable the unit/plist names and asks the daemon's unauthenticated `GET /healthz` for its `version`: the build identity `toolbox version` prints, version plus commit and build time. A daemon whose `/healthz` has no `version` predates the field and counts as differing.

- **Build identities match:** nothing more; no `launchctl` or `systemctl` runs.
- **The unit runs this CLI's own binary** (the same file once symlinks are resolved, so the Homebrew `/opt/homebrew/bin/toolbox` symlink counts) **and the build identity differs or is missing:** the daemon is restarted through its supervisor (`launchctl kickstart -k gui/<uid>/com.filippolmt.toolbox.bridge`, `systemctl --user restart toolbox-bridge.service`), session start waits a few seconds for `/healthz` to report the new build and prints one stderr line saying so. The unit file is not rewritten.
- **The unit runs another binary** (say a local checkout while `PATH` resolves to the Homebrew cask): the unit is never rewritten or restarted. When that daemon's build differs, one stderr line names both builds and `toolbox bridge install` as the way to switch the bridge to the running binary.
- **An unreachable daemon, an unreadable unit, a CLI that cannot locate its own binary or a failed restart** is a `toolbox: warning:` line; the session starts anyway.

Without the bridge installed, session start prints only the install tip and probes nothing. A local `make go-build` keeps the version `dev` but stamps the commit (`-dirty` on an uncommitted tree) and the build time, so a rebuilt checkout refreshes the daemon it installed. Release builds stamp all three through GoReleaser.

## Security boundary

What the bridge may let a Shell reach on the host is judged against the [Containment Boundary](../CONTEXT.md#containment-boundary).

The daemon refuses anything that isn't:

1. Bound to `127.0.0.1` (no LAN exposure — checked at listen time); the Linux unix socket is `0600` inside a `0700` dir owned by the same UID the container runs as (`--user`), so it adds no principal beyond the user themselves. The bearer token is required on both transports.
2. Authenticated with the exact bearer token from `~/.toolbox/toolbox/bridge/token` (constant-time compare).
3. `/open`: scheme `http` or `https` only — `file://`, `javascript:`, `data:` etc. are rejected with 400. `/edit`: editor in the fixed allowlist (`code`, `codium` — a client-supplied name never reaches exec) and an absolute, existing host path after `filepath.Clean`, otherwise 400. `/credential`: op in the fixed allowlist (`get`, `store`, `erase` → `git credential fill|approve|reject`), otherwise 400. `/proximo`: subcommand in the fixed allowlist (`up`, `down`, `status`, `errors`, `skill`, `doctor`, `update`, `version`), otherwise 400 — its **arguments** are then forwarded verbatim, with one exception: `--out`/`-o` is rejected, because through the bridge it would write to the *host* filesystem (redirect the shim's stdout in the container instead), and `errors dom` is refused outright because it writes a host file with or without the flag. `/hc`: one of `ls`, `get <terminal>`, `read <terminal> [--lines N]`, `send <terminal> <text>` on a terminal of the host itself (no `machine/` prefix), otherwise 400; the daemon rebuilds the argv with the positionals after `--`, and a `send` reaches only a terminal herdr-core reports as an agent that is `idle` or `done`, otherwise 409 with nothing typed ([Host terminals](#host-terminals)). `/sound`: a non-empty base64 payload, otherwise 400 — the request carries the MP3 **bytes**, never a path, and the daemon picks both the temp file and the player itself (`afplay` on macOS, a fixed probe chain on Linux), so nothing a caller sends reaches exec.
4. Below the route's body cap — the URL length cap on `/open`/`/edit`, 512 KiB on `/sound` (`413` past it), sized for a developer's own chime rather than for herdr's built-in ones.
5. Within the rate limit. `/open`, `/edit`, `/proximo` and `/hc` share one bucket (10/s, burst 5); `/credential` has its own, more generous bucket (30/s, burst 15) so a `git clone` with many HTTPS submodules — a rapid burst of credential lookups — is not throttled into failure. `/sound` has its own bucket too — the same 10/s, burst 5, so the point is separation and not headroom: a run of chimes cannot spend the budget an OAuth redirect needs, and vice versa.

The container side can read `token` because the mount is RO; an attacker who lands shell-equivalent privileges inside the container can therefore *open URLs* on the host browser and *open existing host paths* in an allowlisted editor (non-executing: the editor renders file contents), but cannot exfiltrate the token to a different network namespace (the daemon only accepts `127.0.0.1`, and the container's `127.0.0.1` is a different namespace) and cannot make the daemon exec an arbitrary binary (fixed allowlist, direct exec, no shell). `/proximo` widens that last sentence in one direction only: arbitrary *arguments* reach one known binary, on a gated verb. Argv is passed as a slice to `exec.CommandContext`, so an argument never reaches a word-splitting or globbing context, and the argument-shaped risk that remains — writing to a host path — is what the `--out`/`-o` rule closes. See [ADR-0004](adr/0004-proximo-full-surface-through-the-bridge.md). `/sound` moves the residual risk to the content axis instead of the path axis: any process in the container can make the host play arbitrary audio up to the body cap. That is annoyance, inside the [Containment Boundary](../CONTEXT.md#containment-boundary), and it stays under the ceiling ADR-0004 already declares — the token is readable in the container by design, and the daemon cannot tell which workspace a request came from. See [ADR-0009](adr/0009-sound-handoff-through-the-bridge.md).

`/hc` is the one route that reaches *another program's input*: any container holding the token can type a prompt into an agent herdr.app runs on the host, which then acts with the host's permissions. The gate keeps that to agents waiting for input — never a shell, never a dialog (`--force` is not bridged), never a verb that runs a program — but the prompt itself is the point of the route, so a host agent should be treated like any other reader of untrusted input. [`host_terminal_relay: false`](configuration.md#host_terminal_relay) turns the route off without touching the rest of the bridge. See [ADR-0025](adr/0025-host-terminal-relay.md).

## Editor shims

`/usr/local/bin/code` (+ `codium` symlink) is a bridge shim, not a real editor — the smoke test asserts the bridge-lib marker in both so a dropped COPY or a shadowing real binary fails the image build. All bridge shims (`xdg-open`, `code`/`codium`, `proximo`, `git-credential-toolbox`, `paplay`) source `/usr/local/lib/toolbox/bridge-lib.sh` for the shared transport (state-dir location, readiness checks, curl POST — `TestShimPathsMatchGoConstants` pins the state dir there against `bridge.ContainerDir`); each shim keeps only its own validation, messages, and exit policy. Behaviour:

- No args → `.`. Each path arg is resolved to absolute (`realpath -m` against `$PWD`) and must land under one of the workspace's two mount points, which the shim translates differently: under `/workspace` the prefix is swapped for `$TOOLBOX_HOST_WORKSPACE` (injected by `sessionplan` in every shell); under the **host-path mirror** — `mountplan.WorkspaceMirrorPath`, which is also the shell's `WorkingDir` whenever a mirror is allowed, so it's the common case for a bare `code .` — the path already *is* a host path and passes through unchanged. One `POST /edit` per path. The daemon stays workspace-agnostic: it receives host paths only.
- Paths under neither mount point are rejected locally (the host cannot see them); flags (`-g`, `--diff`, …) are rejected honestly rather than silently dropped. Both exit 1 with no POST.
- Daemon-side launch: editor CLI from `PATH`; macOS falls back to `open -a "Visual Studio Code"` / `open -a "VSCodium"` when the CLI shim isn't installed (per-OS split in `internal/bridge/editor_darwin.go` / `editor_linux.go`). The lookup sees the daemon's own `PATH` and the installed app bundles — **not** the user's shell aliases, so `code` aliased to `codium` on the host does not make `code` work in the container; the launch failure lands in the audit log with the launcher's stderr appended (`runQuiet`).
- Fallback hints mirror `xdg-open` (`toolbox bridge install` when state is missing, `status` when unreachable, "update the host toolbox CLI" on 404 from a pre-`/edit` daemon) — but unlike `xdg-open` (exit 0 so OAuth flows never block) the editor shims exit non-zero: they're interactive commands and a false success is misleading.

## Git credentials

`git clone https://…` for a self-hosted host (Forgejo, Gitea, any HTTPS remote `glab`/`gh` don't cover) prompts on every clone inside the container: the host `~/.gitconfig` is mounted RW so its `credential.helper` line is *visible*, but the helper binary (`osxkeychain`, `manager`, …) either doesn't exist in the Debian image or can't reach the host's OS keychain — it yields nothing and git falls back to a terminal prompt.

`/credential` closes that gap by forwarding the [git credential helper protocol](https://git-scm.com/docs/gitcredentials) to the host, where `git credential fill|approve|reject` delegates to whatever the host is configured with — the **macOS Keychain**, or **libsecret / gnome-keyring** on a Linux host. Nothing is stored on the container disk, and it works for any HTTPS host.

- Container-side helper: `/usr/local/bin/git-credential-toolbox` reads the credential request git writes on its stdin, POSTs `{op, input}` to `/credential`, and writes the host's response back to git. Like `xdg-open` (and unlike `code`/`proximo`) it **always exits 0** — a missing or unreachable bridge degrades to git's normal prompt, never aborting a clone.
- Registration: `entrypoint.sh` writes `credential.helper !/usr/local/bin/git-credential-toolbox` into the **system** gitconfig (`/etc/gitconfig`, container-local, gone with the AutoRemove container) when the bridge token is present — the host RW `~/.gitconfig` is never touched (same discipline as the `glab` helper in `init.d/60-glab.sh`). The absolute path keeps the helper working even under a scrubbed `PATH` (e.g. `brew tap`). This is a **global** helper (consulted for every HTTPS host); because system config is read before the host's global `~/.gitconfig`, it is tried first and short-circuits the host's keychain helper on a hit.
- Helper-name aliases: `git-credential-osxkeychain`, `git-credential-manager`, `git-credential-manager-core`, `git-credential-libsecret` are symlinks to the shim. When the host `~/.gitconfig` names one of these (absent in the Debian image), git resolves it to the bridge instead of printing `'credential-<x>' is not a git command`. The built-in `store`/`cache` helpers ship with git and are deliberately **not** aliased — they keep their real in-container behaviour.
- Daemon-side: `runHostCredential` execs `git credential <fill|approve|reject>` with `GIT_TERMINAL_PROMPT=0` (the daemon has no TTY and must never block). That silences git's own prompt only: a host helper's GUI or browser flow (Git Credential Manager) and an askpass program can still appear, which is how a first clone gets its password. A caller that would rather get no credential than wait on one sets `GCM_INTERACTIVE=never` (or `false`, `0`) in the container; the shim then sends `no_prompt`, and the daemon also sets `GCM_INTERACTIVE=never`, `credential.interactive=false` and empty askpass for that one exec. Exported shell-wide, it applies to every git command in the container, a first clone included, which then gets no prompt either. It cannot silence a macOS Keychain access dialog — no setting does — so a helper whose path changed (a Homebrew git upgrade) can still hold such a request for the 60s budget. An older daemon ignores the field. A first-time `store` may raise a host keychain authorization dialog, so `/credential` gets a 60s budget (vs the shared 5s `requestTimeout`), the write deadline pushed per-response like `/proximo`. The exchange body is never logged — only op + exit.
- First clone: enter the credential once; git's `store` writes it into the host keychain. Subsequent clones (even from a fresh shell) get it back silently via `get`.
- Host prerequisite: the forwarding only persists credentials if the **host** git has a working `credential.helper` (macOS `osxkeychain`; Linux `libsecret`, which needs `git-credential-libsecret` installed). Without one, `git credential fill` returns nothing and every clone re-prompts. `toolbox bridge install` and `toolbox config doctor` warn when no helper is configured, or when a configured plain-name helper's `git-credential-<name>` binary is nowhere git would find it (`bridge.CheckHostCredentialHelper`). The lookup mirrors git's own resolution order — `git --exec-path` first, then `PATH` — because both Apple git and Homebrew git ship `git-credential-osxkeychain` under `libexec/git-core` and never in a `bin/` dir on `PATH`: a `PATH`-only check warned on every macOS host about a helper that already worked.
- Credential Owner hosts: a host `gh` or `glab` is logged in to inside the container is that CLI's [Credential Owner](../CONTEXT.md#credential-owner). At start, `init.d/02-gh.sh` registers `gh auth git-credential` for every host `gh auth status --json hosts` reports as authenticated (its active account answers), and `init.d/60-glab.sh` registers `glab auth git-credential` for every authenticated `glab` host; both by absolute path, in the system gitconfig, and each records its hosts in `/etc/toolbox/credential-owners` (container-local, cleared by the entrypoint at every start). For a host listed there the shim declines all three operations — `get`, `store` and `erase` — with no output and exit 0, whether git reaches it by name or through a host `~/.gitconfig` alias such as `osxkeychain`, so the CLI's token never reaches the host keychain and a rejection never erases the host's entry. Every other host is forwarded as above. A login or logout mid-session takes effect at the next start; `gh auth logout` / `glab auth logout` is the way back to the bridge.
- A push refused for missing `workflow` scope on a host still on the bridge is the host credential's scope: [troubleshooting](troubleshooting.md#git-push-is-refused-for-a-change-under-githubworkflows).
- Opt out without uninstalling the bridge: set `GIT_CREDENTIAL_BRIDGE=0` via the [`env:` passthrough](configuration.md#env-passthrough) in `.toolbox.yaml` — the shim and the entrypoint registration both honor it. It leaves the `gh` and `glab` helpers registered. (The key is un-prefixed on purpose: `config.ValidateEnv` reserves the `TOOLBOX_` prefix, so a `TOOLBOX_*` opt-out couldn't travel through `env:`.)

## Agent sounds

herdr runs inside the container, and its agent-state chimes never played: the Linux build carries no audio backend and spawns an external player instead (`paplay`, `pw-play`, `ffplay`, `mpg123`, `mpv`, in that order), while the image has none of the five, no `/dev/snd` and no sound-server socket. `/sound` moves the **playback** to the host and leaves herdr as the source of the signal — which sound, for which agent, and when all stay its decision.

- Container-side: `/usr/local/bin/paplay` is a bridge shim, not a PulseAudio client — it answers to the **first name herdr probes for**, which is what selects it out of that chain (glossary: [Probed Shim](../CONTEXT.md#probed-shim)). Nothing calls it. It POSTs `{name, data}` — the MP3 **bytes**, base64-encoded, because the temp file herdr wrote lives in the container's `/tmp` where the host cannot read it (glossary: [Sound Handoff](../CONTEXT.md#sound-handoff)).
- It exits **non-zero and silent** when the bridge is unreachable, on purpose: herdr then tries the other four names, finds them missing, and writes its own `no mp3-capable audio player available` line — the same log that diagnosed the original defect. The one human-facing hint stays the install tip `toolbox shell` prints.
- Daemon-side: `playSound` writes the bytes to a temp file it names itself and spawns `afplay` (macOS) or the first installed player of the same chain (Linux) **detached**, answering `200` immediately. Blocking would queue two completions moments apart; the cost is that a failing player cannot be reported back **to the shim** — the request is answered before the first sample plays. It is reported into the daemon log instead: the goroutine that reaps the player logs its exit status and how long it lived, next to the handler's own `sound: ok`, and what the player wrote to `stderr` is read back onto that same line rather than left in `/dev/null` — an exit status is worth little without the sentence that explains it. That lifetime is the diagnostic for a *cut* chime — a player that lived as long as the MP3 puts the truncation past the player, in the host's output device, while one gone in milliseconds puts it here. A spawned player gets a deadline (`soundTimeout`), and the reaping goroutine removes the temp file.
- **One chime at a time**: a chime is seconds of audio, herdr coalesces only pane states far closer together than that, and two players on one output device replay the same MP3 out of phase — heard as a chime that garbles or cuts, not as two chimes. So a `/sound` request that arrives while a player is still running is answered `200` and **dropped**, with `sound: skipped` in the log. Dropping the later chime beats truncating the one already playing: overlapping chimes are indistinguishable to the listener anyway.
- Not delivered here: **when** a sound fires. That predicate is herdr's and is hardcoded — `Request` (an agent waiting on a human) always, `Done` only when the pane's tab is inactive or the terminal window unfocused. See [ADR-0009](adr/0009-sound-handoff-through-the-bridge.md).

### The herdr side

Two keys in `~/.config/herdr/config.toml` complete the channel, and **the image writes neither** — that path is one host-global RW bind shared by every toolbox container, so an `init.d` script writing it would edit the developer's own file on behalf of every project. Set them once, by hand:

```toml
[ui.sound]
enabled = true          # upstream default; explicit so a default flip can't mute the channel

[ui.toast]
delivery = "terminal"   # optional banner: OSC 9 on the client's stdout, which is the docker exec TTY
```

- `ui.sound.enabled` is **already the upstream default** — which is why the original defect was silent rather than absent: herdr was firing the sound and losing it, warning into `herdr-client.log` where nobody looks. Pinning it in the file is a statement of intent, not a fix.
- `ui.toast.delivery` defaults to `off` and gates only the banner. Sound and toast are independent `ServerMessage`s, so leaving it `off` costs no chime. On macOS the banner is additionally suppressed while the terminal surface is focused, by a hardcoded upstream default — the two gates happen to compose, since `Done` is emitted only when the window is unfocused, which is when the banner shows.
- `herdr config check` validates the file; a running server picks the change up on `herdr server reload-config` (or the `reload_config` keybind), not before.
- Outside herdr entirely: `bell-features = system` in the host terminal's own config is a net that always sounds, with no `Done`/`Request` distinction and the wrong predicate (it is the bell of the program in the pane). A net, not a solution.

## Host terminals

The [Host Terminal Relay](../CONTEXT.md#host-terminal-relay): an agent in the [Herdr Core Shell](herdr.md) talks to an agent herdr.app runs on the host. The host already reaches the Shell (`hc send toolbox/t2 "…"` from a host terminal); the Shell's own `hc` has no machine for the host, so `hc-host` goes through the bridge:

```sh
hc-host ls                       # the host's terminals: address, agent, status
hc-host read t2 --lines 40       # a host terminal's screen and history
hc-host send t2 "review the diff in ~/src/app"
```

`send` prefixes the text with the reply address, `[from toolbox/t3]` (`TOOLBOX_HERDR_MACHINE`/`HC_TERMINAL_ID`), so the host agent answers with `hc send toolbox/t3 "…"` and the answer arrives as a message in the Shell's terminal; there is no `wait` through the bridge. It is refused with nothing typed unless the target is an agent that is `idle` or `done`; on `idle` the daemon also passes `--if idle`, so hc checks again at the keystrokes. `hc-host` works only where `TOOLBOX_HERDR_MACHINE` is set, which `toolbox herdr` does for the Herdr Core Shell; a Shell started by an older toolbox needs `toolbox herdr stop` and `toolbox herdr`. The daemon finds `hc` on its PATH or in `~/.local/bin`, where herdr-core installs it. [`host_terminal_relay: false`](configuration.md#host_terminal_relay) in the host's `~/.toolbox.yaml` turns the route off for every container (403, with the reason), read on each request. Step-by-step use: [Agents on the host](herdr.md#agents-on-the-host).

## Mount gating

`bridge: true` in config (default — `internal/config/plan.go` seeds it) causes `mountplan.Defaults` (`internal/mountplan/defaults.go`) to append the three bridge binds (RO state ×2 targets + RW `bridge-run`). Setting `bridge: false` drops all three; the in-container wrapper has nothing to talk to and falls back to the one-line tip emitted by `cmd/shell.go` ("install the host daemon with `toolbox bridge install`"). The toggle lives outside `tools:` because it's host-side — it does not invalidate the image hash.

## Uninstall surface

```bash
toolbox bridge uninstall   # supervisor unit + state dir
```

`uninstall` removes only what `install` wrote: the supervisor unit (LaunchAgent plist / systemd user unit) and the state dir `~/.toolbox/toolbox/bridge` (token + port + pid + log), the pre-rename `~/.toolbox/browser` included. No system-level files, no `sudo` (refused outright — see [quick start](#quick-start)), no Homebrew formula touch.

Wiping the state dir is **best-effort on macOS**. Every open `toolbox shell` that has the bridge enabled (the default — [`bridge: false`](#mount-gating) drops the mounts) bind-mounts `~/.toolbox/toolbox/bridge/run` read-write, and Docker Desktop shares that path into the VM over its [Host Share](../CONTEXT.md#host-share), which refuses the unlink with `permission denied` — a mount held open, not a broken permission. (On a native-Linux host the bind lives only in the container's mount namespace, so the directory is removed cleanly and you never see this.) The daemon is already stopped and unregistered at that point, so the command warns and exits 0 rather than reporting a rollback that did not happen:

```
$ toolbox bridge uninstall
warning: bridge state dir /Users/you/.toolbox/toolbox/bridge not removed: unlinkat …/run: permission denied
close any open toolbox shells (they bind-mount the state dir) and re-run
bridge: daemon removed; state dir left behind
```

Close the shells and re-run, or `rm -rf ~/.toolbox/toolbox/bridge` once they are gone. A clean run prints `bridge: uninstalled` and nothing on stderr. One case still fails outright: if the `token` file survived the removal — or its absence cannot be established at all — the command exits non-zero, because a later `install` would otherwise pick the old token back up instead of generating a fresh one.

## Claude in Chrome

Claude Code inside `toolbox shell` can drive the Chrome on the host through the [Claude in Chrome](https://code.claude.com/docs/en/chrome) extension. This does **not** go through the bridge, and the toolbox adds nothing for it: Claude Code and the extension meet on Anthropic's relay, matched by claude.ai account and organization, so the container only needs outbound access to the relay host the upstream page lists — a proxy or IP allowlist that blocks it leaves "No browsers are connected". The extension's local transport, a native messaging host listening on a unix socket in the host's `/tmp`, is out of reach: the container does not share that directory.

Start the session with `claude --chrome`, then run `/chrome` at its prompt to check the connection and pick a browser when more than one is connected. It needs an OAuth login (`/login`) in the container, with the extension signed in to the organization `/status` shows; the upstream page lists the credentials that keep the integration off, and why a project's own settings cannot switch it on.

Scope it deliberately. A session started with `--chrome` — and, once `/chrome` makes the integration the default, every Claude session in the shell, sub-agents and auto mode included — acts in a browser that holds your logins. Prefer `--chrome` for the task that needs them. The extension's per-site allowlist is not a guard in auto mode: when the auto mode classifier approves a browser call, the extension skips its own site check unless a permission rule denies that site, so a site you never want touched belongs in a deny rule. For anything that does not need your sessions — testing a local app, a `.test` route — use Playwright in the container, whose browsers [persist on the host](internals/shell-start.md#playwright-browser-cache-sync) and hold none of your logins. Other agents (Codex, pi) cannot use the extension; exposing the host Chrome to them over `--remote-debugging-port` would hand the container an unauthenticated port that controls that browser, so they stay on Playwright too.

## Troubleshooting

- `toolbox bridge status` prints state-dir path, token presence, port, supervisor install + run state, and the platform-specific detail line (`launchctl print` excerpt on macOS, `systemctl --user status` excerpt on Linux). On Linux it also prints the unix socket path and whether the daemon has bound it (`present=true`).
- Stale socket after a daemon crash (SIGKILL skips the unlink): the shim gets `000` and falls back to TCP; the daemon unlinks-before-listen on restart, so `systemctl --user restart toolbox-bridge` always recovers.
- Daemon log: `~/.toolbox/toolbox/bridge/log` — opened in append mode by the daemon, no built-in rotation; truncate or `logrotate` it yourself if it grows.
- Container-side wrapper failures (no port file, no host route) surface as a single-line tip on shell entry (`cmd/shell.go`'s "bridge tip" path); the wrapper itself exits non-zero so callers can detect the failure.

See also: [proximo](proximo.md) for the `/proximo` endpoint that drives the host proximo stack from inside the shell, and [`toolbox shell` port publishing](commands.md#toolbox-shell) for the inverse direction (host → container connections).
