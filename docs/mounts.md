# Mounts

How the container sees host paths: the isolated `~/.toolbox/` credential layout, the `mounts:` merge semantics for overriding defaults, the `mounts_root` global retarget, startup hooks, and the `toolbox mounts` CLI. Config-key reference lives in [configuration](configuration.md); the `toolbox mounts` command summary in [commands](commands.md#toolbox-mounts).

## Auth isolation under `~/.toolbox/`

Every credential path the container sees lives under `~/.toolbox/` on the host (`.claude`, `state`, `gh`, `glab`, `cf/{auth,config}`, …) or is a symlink to the host's real file (`ssh`, `gitconfig`). Canonical list in `internal/mountplan/defaults.go`, exposed as `mountplan.Defaults()`. `~/.secrets` is intentionally NOT mounted.

So by default the container never sees the real `~/.ssh`, `~/.gitconfig`, `~/.claude`, etc. directly — `gh auth login` inside the container writes to `~/.toolbox/gh/` on the host, not to the host's `~/.config/gh/`. To opt individual CLIs into the host's real credential path instead, see [inherit-host-auth](configuration.md#inherit-host-auth). To restore the agents' personal config (settings, instructions, prompts) after a machine wipe, see [restoring personal agent config from dotfiles](#restoring-personal-agent-config-from-dotfiles).

cf spreads state across two binds because it keeps credentials and user configuration under unrelated app directories with no override: `~/.config/cloudflare/` holds OAuth tokens and named profiles, while `~/.config/.cf/config.json` holds context defaults and preferences.

The bind sources are nested under one `~/.toolbox/cf/` root so the host layout stays flat. The mount names read inverted against those app dirs on purpose: `cf-auth` backs the credential dir (`cloudflare`) and `cf-config` the preferences dir (`.cf`), named after what they hold rather than after the upstream directory, and kept stable because the names are user-visible in `mounts:` patches and `--share cf`.

## Restoring personal agent config from dotfiles

The bundled agents keep their personal config in host directories, so a dotfiles manager running on the host (chezmoi, GNU Stow, a git checkout plus a copy script) can restore it after a machine wipe without any toolbox setting. Each agent home is a default mount, by name: `claude` (the Claude Code config dir, `CLAUDE_CONFIG_DIR` in the image, so `settings.json`, `CLAUDE.md`, skills and plugin settings), `codex` (`config.toml`, rules, prompts) and `pi` (`agent/` under it: `settings.json`, extensions). Their host sources are listed in `mountplan.Defaults()` (`internal/mountplan/defaults.go`) and printed by [`toolbox mounts`](#mounts-cli). Under [`mounts_root`](#mounts_root-retarget) or a [profile](#profiles) the same files live under that root (`~/.toolbox/profiles/<name>/.claude`, …), so restore into each root you use.

Three rules:

- **Leave credentials and per-machine state out of the repository.** Claude's `.credentials.json` and `.claude.json`, Codex's `auth.json` and pi's `agent/auth.json` hold tokens and account state, and the session directories next to them hold transcripts. A dotfiles repository is meant to be pushed and cloned on other machines; these files are not. Each agent's login inside `toolbox shell` recreates them once per machine.
- **Copy files, do not symlink them.** A link to a file is resolved by the container against its own filesystem, where the dotfiles repository is not mounted, so it dangles inside the Shell, whether absolute or relative. A link to the agent home directory itself does bind, because toolbox resolves a mount source's symlinks on the host (`resolveOne` in `internal/mountplan/resolve.go`), but then the bind is the repository: the container writes credentials, sessions and Init Sequence output straight into the dotfiles checkout. Stow folds a missing directory into one such link, which is the usual state after a wipe. Use a manager mode that writes real files into a real directory, such as chezmoi's default or a `cp`/`rsync` script.
- **Do not capture what the image writes in.** The [Init Sequence](../CONTEXT.md#init-sequence) writes into the agent homes on every start. [Agent Wiring](../CONTEXT.md#agent-wiring) merges hooks into the agent's own files, such as Claude's `settings.json`, other scripts patch or prune entries, and the bundled tools' skills land beside the developer's under Claude's `skills/`; the scripts that do it, and the files each one touches, are in `internal/build/assets/init.d/`. [`proximo skill install`](proximo.md#lifecycle-from-inside-the-container-bridge-shim) adds skills to the Claude and Codex homes too. After a start the host copy differs from the repository by those entries: keep them out of the repository, since the next start writes them again.

Run the dotfiles apply on the host before `toolbox shell`. The agent homes are bind mounts, so a Shell already running sees the new files at once as long as the apply writes into the existing directory; one that removes and recreates the directory leaves the running Shell bound to the old one until `toolbox stop`. An agent session already open may need a restart to read the files.

A setting every developer of a team should get reaches them through the organisation's own channel, such as Claude Code managed settings, not through each developer's dotfiles. Beneath the developer's config the image already ships its own [Image Defaults](../CONTEXT.md#image-default), which need no restoring.

## SSH host-key trust (git over SSH)

Git operations against SSH remotes (`git@github.com`, `git@gitlab.com`, …) work without re-prompting host-key verification on every call. Because the `ssh` mount is a read-only symlink to the host, the Debian default (`StrictHostKeyChecking ask` + `UserKnownHostsFile ~/.ssh/known_hosts`) would deadlock inside the container — ssh prompts on first contact but cannot persist the accepted key to the read-only `known_hosts`, so the prompt returns forever.

The image ships `/etc/ssh/ssh_config.d/10-toolbox.conf` (baked, system-wide) that sets:

- `StrictHostKeyChecking accept-new` — host keys are trusted on first contact without a prompt, while *changed* keys are still rejected (anti-MITM).
- `UserKnownHostsFile ~/.toolbox-state/known_hosts` — known_hosts lives on the writable, persistent `state` mount instead of the read-only `~/.ssh/known_hosts`, so accepted keys survive `toolbox stop` and never re-prompt on the next session.

The `ssh` mount stays read-only by design — the host's private keys are the most sensitive asset and the container must not be able to rewrite them, so this trust handling deliberately avoids making it writable. Build seam in [image-build internals](internals/image-build.md). The state mount itself is the writable `state` default in `internal/mountplan/defaults.go`. The `gitconfig` mount is read-write (host-synced both ways) so `git config` inside the container edits the real host `~/.gitconfig`; re-lock it with a `readonly: true` patch or drop it with `disabled: true` if you want isolation.

## `mounts:` merge semantics

User-declared mounts in `.toolbox.yaml` patch / replace / append / disable defaults by `name` (see `mergeMounts` in `internal/mountplan/merge.go`). The `mounts:` list is merged on top of the defaults — you only declare what changes. Each user entry is interpreted by `name`:

| Form | Behavior |
|------|----------|
| `name` matches a default, `target` omitted | **Patch**: only the fields you set override the default (typically `source`). |
| `name` matches a default, `target` set | **Replace**: the entire default entry is swapped for yours. |
| `name` not a default (or omitted) | **Append**: added after the default set. |
| `name` matches a default, `disabled: true` | **Remove**: the default is dropped from the resolved set. |

Default mount names come from `mountplan.Defaults()` — run `toolbox mounts list --defaults-only` for the full canonical set. A patch referencing an unknown name fails `Plan()` loudly at startup so typos surface immediately.

Examples:

```yaml
mounts:
  # Retarget the gws auth dir to a custom host path.
  - name: gws
    source: /Volumes/work/creds/gws

  # Drop the Docker socket bind for a project that shouldn't see it.
  - name: docker-sock
    disabled: true

  # Add an extra project-specific mount.
  - name: project-data
    source: /opt/data
    target: /data
    readonly: true
```

Bool fields in a *patch* can flip `false → true` but not `true → false` (mapstructure can't tell "not set" from `false`). For that case, use the replace form by also setting `target`.

Validation: any entry that sets `target` (replace or anonymous append) must also set a non-empty `source`. An empty source would silently bind the current working directory, so it's rejected at startup.

### Source paths

`source` accepts (resolved by `resolveAll` against the dir from which `toolbox shell` was invoked):

- absolute paths (`/Volumes/work/creds/gws`),
- home-relative paths (`~/credentials/github` — `~` expands to the host user's home),
- CWD-relative paths (`./test`, `../shared/data`, or plain `data`) — resolved against the directory you invoked `toolbox shell` from, which is normally the project root.

CWD resolution lets per-project `.toolbox.yaml` reference paths inside the project without hardcoding absolute prefixes:

```yaml
mounts:
  - name: project-data
    source: ./fixtures
    target: /workspace/fixtures
    create_if_missing: true
```

## `mounts_root` retarget

When you want every toolbox-managed credential / state dir to live somewhere other than `~/.toolbox/` (encrypted volume, shared work drive, alternate user home), set `mounts_root` instead of patching each entry individually:

```yaml
# Move ~/.toolbox/.claude → /Volumes/work/toolbox/.claude,
# ~/.toolbox/gh → /Volumes/work/toolbox/gh, and so on for every credential and state default.
mounts_root: /Volumes/work/toolbox

mounts:
  # Per-mount patches still win — gws stays on a different drive.
  - name: gws
    source: /Volumes/secure/gws
```

Setting `mounts_root: /custom/path` rewrites every default mount whose Source starts with `~/.toolbox/` to live under the new root, applied *before* the user merge inside `mountplan.Merge`. Per-mount patches still win, so a global root + a single per-name override coexist. `docker-sock` and `SymlinkFrom` targets are not touched (they reference real host paths, not toolbox-managed mirrors), and neither are the `bridge` mounts: the bridge daemon keeps its token and socket under `~/.toolbox/toolbox/bridge` whatever the root, so moving them would bind empty dirs.

`mounts_root` accepts absolute paths (`/Volumes/work/toolbox`), home-relative paths (`~/work/toolbox-state`) and the empty string, which is the **reset**: `toolbox mounts root ""` removes the key from the targeted file so the defaults return to `~/.toolbox/`. Removing beats writing `mounts_root: ""`, which would keep shadowing whatever the layer below sets — reset the global file and a project file's root still applies in its project, reset the project file and the global root takes over again. Relative paths are rejected at startup by `config.ValidateMountsRoot`. Bare `~` is rejected too — it would rewrite `~/.toolbox/.claude` to `~/.claude`, exposing toolbox state on the real host home and defeating credential isolation. Use a sub-path (`~/toolbox-state`) or an absolute path.

**Scope: global vs per-project.** `mounts_root` follows the same precedence as every other config field:

| Where you set it | Effect |
|------------------|--------|
| `~/.toolbox.yaml` only | Applied to every `toolbox shell`, in every project. |
| `./.toolbox.yaml` only | Applied when `toolbox shell` runs in that directory or below it, unless a nearer `.toolbox.yaml` sits in between. |
| Both | Project file replaces the global value for that project; other projects keep the global one. (Scalar field — no concatenation.) |

`mounts_root` is applied first to retarget the defaults; per-name `mounts:` patches are then layered on top, so a single mount can still escape the global root in any one project. Other projects keep using the global root unchanged.

**Migration note.** `mounts_root` only changes where the container *binds* its state — it does not move data. If you already have credentials and history in `~/.toolbox/` and switch to a new root, the new directories are auto-created empty (per default `create_if_missing: true`) and the original `~/.toolbox/` data is left untouched. Move it yourself before the next `toolbox shell` if you want continuity:

```bash
# Stop any running toolbox, then carry your state over.
toolbox stop
mv ~/.toolbox /Volumes/work/toolbox
```

## Profiles

`toolbox shell --profile <name>` is a per-invocation `mounts_root` set to
`~/.toolbox/profiles/<name>` — the same retarget described above, but chosen at
the command line instead of the config file, and namespaced to its own
container. Its purpose is switching *identity*: a second Claude subscription, a
work vs. personal `gh`/`codex`/`gcloud`. Every default mount under `~/.toolbox/`
but the bridge's moves into the profile root, so all bundled CLIs read that profile's own
credentials. See [profiles usage](commands.md#profiles) for the command-line
side.

Two things stay shared with the host regardless of the profile, because they are
machine identity / infrastructure, not per-account credentials:

- **SSH keys and git config** — `~/.ssh` and `~/.gitconfig` are `SymlinkFrom`
  mounts pointing at the real host files, so even with the source path
  retargeted they still resolve to the host. Git commit identity and SSH keys
  are the same across every profile, and cannot be selected with `--share`.
- **The host bridge** — the `bridge` mounts carry the bridge daemon's
  token/socket from `~/.toolbox/toolbox/bridge`; retargeting them would bind
  empty dirs and break in-container `xdg-open`/editor/proximo forwarding, so a
  profile always keeps them on the host root.

`--share <tool,...>` opts individual tools back onto the host root while the rest
stay isolated — the token matches a `toolbox mounts` name, and a prefix like
`cf` covers that tool's split mounts. A `--share` name matching no
shareable mount is rejected, so a typo can't silently isolate everything.

Because a profile is a fresh root, each one re-downloads regenerable caches
— the language toolchains' global roots and every per-tool
[Tool Cache](../CONTEXT.md#tool-cache) bind — on first use, expected, and the cost
of full isolation. Like `mounts_root`, a profile changes only where state
*binds*; it never moves existing data.

Only the toolbox-managed default mounts are retargeted into a profile. A custom
entry you add to `mounts:` with an explicit `~/.toolbox/…` source is left on the
host root (your explicit path is respected, not silently rewritten); toolbox
prints a warning naming it. Give it a profile-specific source if you want that
mount isolated too. Switching `--profile`/`--share` on a workspace session opens
a distinct container, so profiles coexist without a `toolbox stop`.

### One folder per client

To tie an identity to a directory instead of a flag, put an untracked
`.toolbox.yaml` in the folder that holds that client's repositories and point
`mounts_root` at a profile root:

```yaml
# ~/projects/client-a/.toolbox.yaml
mounts_root: ~/.toolbox/profiles/client-a
```

Every `toolbox shell` started in that folder or below then reads and writes
`client-a`'s credentials (claude, azure, oci, gcloud, gh, …), the same set
`toolbox shell --profile client-a` binds from anywhere else, because a profile
root is `~/.toolbox/profiles/<name>`. What only the flag adds is `--share` and a
container of its own beside the default shell of the same directory. Keep the
whole root per client rather than patching single tools under `mounts:`: a tool
left out of the patches runs on the default identity inside the client's
folder, silently. A second account of the same provider *within* one client can
still use that CLI's own profiles (`az account set`, `oci --profile`,
`gcloud config configurations`); keep different clients in different folders,
since every credential mounted into a Shell is usable by the code running in it.

Which root a Shell binds, strongest first:

1. `--profile <name>` → `~/.toolbox/profiles/<name>`, whatever the config says.
2. `--config <file>`: its `mounts_root`, and neither file below is read.
3. `mounts_root` in the nearest `.toolbox.yaml` walking up from the current directory.
4. `mounts_root` in `~/.toolbox.yaml`.
5. `~/.toolbox/` — the default identity. `mounts_root` has no `TOOLBOX_*`
   environment override.

A tool listed in [`inherit_host_auth`](configuration.md#inherit-host-auth)
reads the host's own credential path under any of these.

**Limits.** Only the *nearest* `.toolbox.yaml` is loaded: a repository inside the
client folder that ships its own `.toolbox.yaml` hides the folder's file, and a
Shell started in that repository takes that file's `mounts_root`, else the global
one, else the default identity — with no warning. Use `--profile <name>` there.
SSH keys and git config stay shared across every profile (see above), so a
per-client key in `~/.ssh` is readable from any Shell.

## Persisting a user-installed tool's state

The default mounts cover the *bundled* tools — the ones declared in `internal/catalog` and installed by the image (`claude`, `codex`, `gh`, `glab`, `herdr`, …). A tool you install yourself inside the container is a different case, and the split is easy to misread: the package-manager mounts (`~/.npm-global`, `pnpm`, `uv`, `go`) persist **binaries**, not the configuration and state those binaries write into `$HOME`. So `npm install -g some-cli` survives `toolbox stop`, while the credentials, settings, and history `some-cli` then writes under `~/.some-cli/` do not.

Adding a catalog row is not the fix: `TestCatalogDockerfilePresence` requires every catalog key to appear in the embedded Dockerfile, so a row for a tool the image does not install fails `make go-test`. Reach for one of these instead, cheapest first.

**1. Relocate the tool's config directory onto an existing mount.** Best option when the tool honours an env override for its config path, because it needs no new mount and no code change — the same trick the image already uses for `known_hosts` and `UV_TOOL_BIN_DIR`. Point the override at `~/.toolbox-state/`, the container side of the always-present `state` mount, via [`env:` passthrough](configuration.md#env-passthrough) in `~/.toolbox.yaml`:

```yaml
env:
  SOME_CLI_CONFIG_DIR: /home/toolbox/.toolbox-state/some-cli
```

Check the tool's own documentation for the variable name — `<TOOL>_CONFIG_DIR` and `<TOOL>_HOME` are the usual spellings; a tool that exposes no override at all belongs in option 2. Env vars are read at container creation, so run `toolbox stop` once after editing the config, and copy the existing directory across first if you don't want to re-authenticate:

```console
$ mkdir -p ~/.toolbox-state/some-cli && cp -a ~/.some-cli/. ~/.toolbox-state/some-cli/
```

**2. Give the directory a mount of its own.** For a tool with no env override but a stable config path, append an entry to `mounts:` — the [append form](#mounts-merge-semantics), since the name matches no default:

```yaml
mounts:
  - name: some-cli
    source: ~/.toolbox/some-cli
    target: /home/toolbox/.some-cli
```

Per-project in the repo's `.toolbox.yaml`, or global in `~/.toolbox.yaml` if the tool follows you everywhere. Bindings are fixed at container creation, so this too takes a `toolbox stop`.

A mount you add stays on the host root under a [profile](#profiles), so every profile shares that state: the config is chosen by directory, not by profile. To get a per-profile copy from `--profile` alone, link the directory into `~/.toolbox-state/` from a [startup hook](#startup-hooks) instead — the `state` mount follows the profile. [`examples/startup.d/npm-cli-with-state.sh`](https://github.com/filippolmt/toolbox/tree/main/examples/startup.d/npm-cli-with-state.sh) does this for an npm CLI, and copies an agent skill the package ships into `~/.claude/skills/`.

**3. Reinstall it on every shell.** Last resort, for tools whose state is genuinely regenerable or whose paths move between versions: do the install from a startup hook (below) and accept the cost on each session.

## Startup hooks

Drop any `*.sh` file into `~/.toolbox/startup.d/` on the host and it will be executed by the entrypoint on every `toolbox shell`, before your zsh prompt. Use this for per-user bootstrap that should not live in the image (installing Claude Code skill packs, `direnv` shims, custom env bootstrap, etc.). Hooks run as the toolbox user, share the mounted credentials, and can write to the per-user npm prefix at `~/.toolbox/npm-global/` (`~/.toolbox/profiles/<name>/npm-global/` under a profile) without needing root.

See [`examples/startup.d/`](https://github.com/filippolmt/toolbox/tree/main/examples/startup.d/) for ready-to-copy examples: a single-binary npm CLI installed on first shell, and an npm CLI whose config and state persist per profile.

`startup.d` is a default mount, so a [profile](#profiles) reads its own `~/.toolbox/profiles/<name>/startup.d/` unless `--share startup.d` keeps it on the host root: copy a hook there for every profile that needs it.

### Per-repo startup hooks

When bootstrap logic should live with the project (e.g. installing a one-off lint tool, seeding a fixture DB) instead of in your global `~/.toolbox/startup.d/`, patch the default `startup.d` mount in the repo's `.toolbox.yaml`:

```yaml
mounts:
  - name: startup.d
    source: ./startup.d
```

Then drop hook scripts into `./startup.d/*.sh` at the repo root. The patch retargets the `startup.d` mount by name, so the default `create_if_missing: true` and read-only flags are kept; only the host source changes. Because the source is CWD-relative, it resolves to the repo root when you run `toolbox shell` there, and the hooks only fire for that project. Run `toolbox stop` once after editing `.toolbox.yaml` so the new mount source takes effect ([bindings are fixed at container creation](commands.md#publishing-ports)).

Trade-off vs. the global directory: per-repo hooks let a repo's `.toolbox.yaml` (and any contributor with push access) run code inside your container with your mounted credentials — treat them like any other repo-shipped automation. Commit the `startup.d/` directory if the hooks should be shared, or add it to `.gitignore` for per-user setup.

## Shell customisation

Do **not** edit `~/.zshrc` inside the container: it lives in the image layer and the image build truncates it, so a `toolbox build` (or any pull of a newer image) throws away whatever you added.

Put shell config in `~/.toolbox-state/zshrc.d/*.zsh` instead — that directory is on a read-write mount and survives rebuilds. Every `*.zsh` file in it is sourced by each interactive shell, in filename order, after oh-my-zsh and after the toolbox aliases, so your snippets can override anything the image sets:

```sh
mkdir -p ~/.toolbox-state/zshrc.d
cat > ~/.toolbox-state/zshrc.d/10-mine.zsh <<'EOF'
unalias h 2>/dev/null      # see the caveat below
h() { print "my helper"; }
EOF
```

One caveat, and it is the reason the loader exists: zsh expands aliases at **parse** time, so defining a function named like an existing alias is a parse error, and the error discards the rest of that file, not just the function. The surface is wider than it looks — the image ships `h`, `g`, `d`, `k`, `l`, `ll`, `la`, `tf`, `cdw`, `reload` and more, plus every alias oh-my-zsh's plugins define (`alias` with no argument lists them all). Snippets are therefore sourced with alias expansion disabled, which makes the definition parse; add `unalias <name>` if your function should also win when you type the name. Defining new aliases works normally. → [why, in detail](internals/shell-start.md#user-config-in-zshrcd)

This is for shell config only. For bootstrap that must run once per container start (installing tools, seeding state), use the [startup hooks](#startup-hooks) above.

## CA certificate trust

Drop any CA certificate into `~/.toolbox/certs/` on the host and it is trusted inside the container on the next `toolbox shell` — no flag, no config key. The folder is created empty (mode 0700) when missing and RO-mounted at `/etc/toolbox/certs`; the container can never rewrite your certs. This is the generic complement to [proximo's](proximo.md) tool-specific CA handling: any internal, corporate-proxy, or private-runtime CA belongs here.

At each shell start the entrypoint iterates every top-level file and establishes trust across the four HTTPS client surfaces, mirroring proximo:

1. **System bundle** (curl / git / wget / python-ssl) — each cert is staged under `/usr/local/share/ca-certificates/` and `sudo update-ca-certificates` refreshes `/etc/ssl/certs/ca-certificates.crt`.
2. **NSS database** (Chromium / Firefox / Playwright) — added to `$HOME/.pki/nssdb` via `certutil`.
3. **Node** and 4. **python-requests / certifi** — `NODE_EXTRA_CA_CERTS` and `REQUESTS_CA_BUNDLE` are repointed at the full system bundle, so they trust the public CAs, your CAs, and proximo's CA together.

Details:

- **Formats.** Accepted extensions are `.pem`, `.crt`, `.cer`, `.der` (flat folder, top-level only). PEM passes through; DER is converted automatically via the `python3` standard library — no pre-conversion, no extra image dependency. A file containing multiple concatenated certificates is split so each one is trusted individually.
- **Zero-config and idempotent.** An empty folder is a no-op. Re-shelling never duplicates store entries, and a malformed file is skipped best-effort without aborting boot.
- **Coexists with proximo.** Both proximo's CA and the folder's CAs land in the same system bundle that `NODE_EXTRA_CA_CERTS` / `REQUESTS_CA_BUNDLE` reference.

## Docker volumes

Everything toolbox persists is a directory under `~/.toolbox`, except what has to hold a Unix socket: Docker Desktop's host file sharing cannot `chmod` one, so those directories are Docker volumes, listed by `docker volume ls`. `toolbox stop` and `toolbox stop --all` leave them in place.

| Volume | Created by | Holds | Remove it |
| --- | --- | --- | --- |
| `toolbox-cc-socks` | the first shell with [peer messaging](configuration.md#peer_messaging) | live Claude Code inbox sockets, no data | with no peer-messaging shell running; the next one re-creates it |
| `toolbox-orca-data`, `toolbox-orca-data-<profile>` | `toolbox orca` | Orca's data: pairing identity, paired devices, credentials ([details](orca.md#port-and-log)) | after `toolbox orca stop`; the desktop app must pair again |
| `toolbox-herdr-data`, `toolbox-herdr-data-<profile>` | an older toolbox only | herdr-core's state before it moved to `~/.toolbox/herdr-core` | gone once the Shell is next created; one it kept is named then ([details](herdr.md#where-the-state-lives)) |

Remove one with `docker volume rm <name>`. A volume a container still mounts is refused, never pulled from under it.

## mounts CLI

`toolbox mounts` edits the `mounts:` list / `mounts_root:` key without hand-editing YAML, mapping 1:1 onto the merge semantics above — no new schema shapes:

- `list [--defaults-only]` — effective view from `mountplan.Merge(cfg)`, each row classified against `mountplan.Defaults()` by name: `(default)` / `(patched)` / `(disabled)` / `(user)`. Disabled defaults are listed too (the resolved set drops them).
- `add <name> --source --target [--readonly]` — writes the replace/append form; a name matching a default replaces it wholesale.
- `disable <name>` — writes the `{name, disabled: true}` patch; the name is validated against defaults + user entries first, because a patch referencing an unknown name fails the next `Plan()` load.
- `remove <name>` — deletes a **user-list entry only**. Defaults are not stored in the file, so a default-only name gets an explanatory error pointing at `disable` instead.
- `root <path>` — pre-validates with `config.ValidateMountsRoot`, then writes `mounts_root:`. `root ""` is the reset: the key is **removed** from the targeted file, not written empty (see [resetting a scalar](commands.md#--where-targeting)), so the defaults go back to `~/.toolbox/` and whichever lower layer still sets `mounts_root` takes over.

All writers go through the comment-preserving, doctor-gated `configedit.ApplyChecked` pipeline and accept `--where global|local` (see [--where targeting](commands.md#--where-targeting)) plus `--dry-run`, which prints the file the write would produce and touches nothing (see [dry runs](commands.md#dry-runs)). Unknown names get Levenshtein "did you mean" suggestions.
