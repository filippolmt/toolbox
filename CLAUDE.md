# CLAUDE.md

## Project

**Toolbox** — containerised Debian-slim dev environment managed by a host-side Go CLI (`toolbox shell` enters a disposable workspace). Two artefacts, separate release pipelines: Go CLI (host) + runtime image (container).

## Dev commands

**Go is not installed on the host** — reach every Go command through the `make` targets, which run the `golang` image pinned by `GO_IMAGE_VERSION` in the `Makefile` (cache volume `toolbox-gomod`). `make help` lists them; what the target comments can't carry:

- `make go-build` — targets the host through `TOOLBOX_HOST_OS` / `TOOLBOX_HOST_ARCH` (set by `sessionplan`), since `uname` in a toolbox shell reports the container. Explicit override: `make go-build-macos` (`MACOS_ARCH=amd64` for an Intel Mac).
- `make build` — overwrites the local cache of the registry tag, so the next `./toolbox shell` picks up the freshly built image. Inspect a build through `toolbox-local:build`, which no pull re-points. A linked worktree tags only `toolbox-local:<worktree>`, so parallel builds stay apart; pass `FULL=` to tag more. → [image selection](docs/configuration.md#image-selection)
- One package: `make go-test-one PKG=./internal/mountplan` (optional `RUN=TestFoo`, `TAGS=...`).
- Ad-hoc `docker run -v`/`--mount` from a toolbox shell, daemon gates, new-code preflight, host facts: [development feedback loops](docs/agents/development-feedback.md).

**Pre-push gate** — `make gates` lists what CI would run for the paths you touched since `BASE`, uncommitted work included. Run every command it prints; the path → gate table lives in `.github/scripts/pre-push-gates.py`.

**Coverage: 80%.** `ci.yml` gates **total** coverage (`COVERAGE_MIN`; `make go-coverage`, part of `make go-check`); coverage of changed lines is only reported. → [new-code preflight](docs/agents/development-feedback.md#new-code-preflight)

## Architecture

Host CLI in `cmd/` (cobra) + internal pipelines `config` → `mountplan` → `sessionplan` → `container` (Docker SDK). Runtime image baked from `internal/build/assets/` (Dockerfile + entrypoint + smoke-test + init.d/), embedded so `toolbox build` runs anywhere. Tool catalog (`internal/catalog`) declares every bundled CLI — it drives the init.d bijection, the smoke-test count literals and `inherit_host_auth` eligibility.

[`CONTEXT.md`](CONTEXT.md) is the glossary: every named concept (Mount Plan, Config Schema, Invalidation Floor, Peer Anchor, …) with its meaning, its owning package and why it was named. Before crossing a pipeline seam, use the [heading-first lookup](docs/agents/domain.md#before-exploring); add an entry when a design conversation names a new concept. Topic guides are mapped in [`docs/README.md`](docs/README.md). A rule under `.claude/rules/` carries the guardrail and its test names, the glossary the meaning and the why: link across, one source each.

Shared fs primitives live in `internal/fsx` (listed in its package doc; `Home()` is strict, with an empty-`$HOME` guard). Call them directly, under their own names; soft sites that tolerate an empty home call `os.UserHomeDir`. → [shared-fs-primitives](docs/internals/host-cli.md#shared-fs-primitives)

## Code & language

- **Repo content English.**
- **Organisation-neutral.** Toolbox serves any company and team: nothing in the repo names one (marketplaces, hosts, internal skills, policies). An organisation's own config reaches its developers through its own channel, such as Claude Code's managed settings.
- **Name the pin, not the value.** Renovate moves every pinned tool, so prose names what pins it (`GO_IMAGE_VERSION` in the `Makefile`, `toolchain` in `go.mod`, the Dockerfile `*_VERSION` ARGs) and describes behaviour, not the release it changed in. Same for any moving figure: coverage totals, tool counts, timings. Figures stay only as an enforced threshold, a dated ADR measurement, or in a commit message / PR body.
- `AGENTS.md` is a symlink to this file (Codex CLI). Keep the symlink while Codex is in use.
- Test-first changes: use the `tdd` skill — Specify-Encode-Fulfill, one test at a time; a behavior change and a refactor stay in separate steps and commits ([splitting one](docs/agents/development-feedback.md#splitting-a-commit)).

## Gotchas

Always-on:

- **Host UID mapping**: container runs `--user $(id -u):$(id -g)`; `/home/toolbox` world-writable. Keep the mapping dynamic. → [host-uid](docs/internals/image-build.md#host-uid-mapping)

Path-scoped gotchas live in `.claude/rules/`, each scoped by its own `paths:` frontmatter and lazy-loaded when a matching file is touched. Codex loads none of them — read the relevant file before editing that area:

- [`image-build.md`](.claude/rules/image-build.md) — Dockerfile, catalog, image assets.
- [`container-runtime.md`](.claude/rules/container-runtime.md) — session planning, container creation, reload, peer messaging, `cmd/`.
- [`detached-shells.md`](.claude/rules/detached-shells.md) — Detached, Orca and Herdr Core Shells, their refresh.
- [`image-lifecycle.md`](.claude/rules/image-lifecycle.md) — image freshness, pull, prefetch, reclamation, the Docker client surface.
- [`bridge-proximo.md`](.claude/rules/bridge-proximo.md) — host bridge, OAuth loopback, credentials, git on a Host Share, proximo.
- [`config.md`](.claude/rules/config.md) — config packages, `config|shells|mounts` CLI surfaces.
- [`mounts.md`](.claude/rules/mounts.md) — mount plan, auth isolation, profiles, catalog auth whitelist.
- [`rules.md`](.claude/rules/rules.md) — the rule files themselves: what holds their `paths:` to their prose.

Releases: `v*` tag → GoReleaser + Homebrew. Merge to `main` → image push to GHCR; after merging an image change, follow that run to green with `gh run watch --compact --exit-status` — a red before the merge job's manifest push leaves `:latest` on the previous image with nothing else signalling it; a red from that push on may already have moved it → [publish workflow](.github/workflows/docker-publish-reusable.yml). After a `v*` tag, follow `docker-release.yml` instead: it cancels the main publish on purpose. Check `git ls-remote --tags origin` before tagging. See [`CONTRIBUTING.md`](CONTRIBUTING.md).

## Code intelligence

Code questions go to `codegraph_explore` (CLI: `codegraph explore`, bounded with `--max-files`). No graphify here: after a `graphify install`, remove the `## graphify` block it adds to `.claude/CLAUDE.md` and its `hook-guard` hooks in `.claude/settings.json`.

## Agent skills

### Change workflow

Branches are `feat/<slug>` or `fix/<slug>` (a dependency bump takes `fix/`), enforced by `.github/scripts/check-branch-name.sh`. Unless the user selects a branch, record the starting HEAD and branch before the first commit. Before opening a PR, run `code-review:code-review` (not the built-in `code-review`, which checks neither axis) against that SHA, or the merge-base with `main`, and review the HEAD you push, handing both axes the `make gates` result of that round's HEAD. If a design session re-scoped the issue, update the issue first — the Spec axis reads the tracker. Without a delegation tool, run the Standards and Spec axes as sequential passes and say so. A commit after the review means running it again. The review loop ends on a round where neither axis reports an open finding. Every round is handed the evidence and issue links collected so far, and a round that settles or files a finding is followed by another. A round whose fixes touch only prose (comments, docs, glossary) is closed by one Standards pass on that delta; the Spec axis reruns only when a fix changes behaviour or a spec deliverable. A finding closes in one of three ways:

- **Settled**: shown wrong by evidence (a test, command output, a cited line of code or docs, the issue's text or the user's request), or asking, without such evidence, to reverse a change an earlier round asked for. A later round reopens it only with such evidence.
- **Filed**: outside the PR's scope by the issue's text or the user's request, so it becomes an issue, whose link keeps it closed.
- **Fixed**: every other finding, judgement calls included.

### Issue tracker

Filing or reading an issue or spec (GitHub Issues) → [`docs/agents/issue-tracker.md`](docs/agents/issue-tracker.md).

### Triage labels

Triaging an issue → [`docs/agents/triage-labels.md`](docs/agents/triage-labels.md).

### Domain docs

Glossary or ADR work (single context: `CONTEXT.md` + `docs/adr/`) → [`docs/agents/domain.md`](docs/agents/domain.md).
