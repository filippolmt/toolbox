# syntax=docker/dockerfile:1.29
# Toolbox image. BuildKit required.
#
# Build-time strategy (wall-clock first):
#   1. Every static-binary tool is fetched in its own `fetch-<tool>` stage and
#      lands in the final stage via an independent `COPY --link` layer. Fetch
#      stages run in parallel on cold builds. Those COPYs are declared BELOW the
#      whole RUN tail, just above `USER toolbox` — `--link` makes the layer
#      independent of the filesystem beneath it, so the position costs nothing
#      and buys everything: a bump moves that one layer instead of every RUN
#      under it. No exceptions: every fetch stage writes its artefacts at their
#      final path, so no tail RUN has to relocate one. The rule is NOT
#      rare→frequent here — it is how few consumers a COPY has below it.
#      → CONTEXT.md "Invalidation Floor", ADR 0002
#   2. The final stage's RUN tail holds no tool install any more. It used to
#      hold thirteen, ordered rare→frequent by Renovate cadence so a bump
#      rebuilt only what sat below it; sorting can only make the bottom of a
#      tail cheap, and it does nothing at all about Archive Drift — every tail
#      RUN is parent-chained below the unpinned apt layer, so an archive update
#      moves them all for nothing anyone edited. They are in `fetch-*` stages
#      instead, where a bump moves one `--link` layer and a drift moves none.
#      `pnpm` is the exception, and the only one: corepack materialises it into
#      its own runtime-keyed cache, not a prefix a COPY could carry. Put a new
#      tool in a fetch stage. Two things force one back into the tail — dpkg
#      state (a COPY carries files, not packages; the apt layer takes those)
#      and a RUN that reads a copied file, which drags that COPY back above the
#      whole tail. → ADR 0002 follow-up 2, ADR 0016
#   3. `make build` seeds BuildKit from the CI registry cache
#      (ghcr.io/filippolmt/toolbox:buildcache-main-<arch>).
#
# Fetch-stage convention: artefacts land under /out mirroring the final
# filesystem; the final stage does `COPY --link --from=fetch-<tool> /out/ /`.
# Anything extra a fetch stage installs (unzip, python3, jq) stays out of the
# final image by construction. Run the tool's `--version` inside the fetch
# stage — it's the only thing that catches a wrong-arch or GLIBC-mismatched
# binary before the smoke test.

# Version pins. Renovate-bumped; declared once here (global), re-declared bare
# (no value) immediately above the RUN — not merely inside the stage — that
# consumes them, so a bump lands in that RUN's cache key and not in every one
# below it.
ARG GH_VERSION=2.108.0
ARG GLAB_VERSION=1.140.0
ARG GWS_VERSION=0.22.5
ARG ATUIN_VERSION=18.29.0
ARG HERDR_VERSION=0.9.5
ARG KUBECTL_VERSION=v1.38.0
ARG KUBECTX_VERSION=0.11.0
ARG HELM_VERSION=v4.3.3
ARG TOFU_VERSION=1.13.12
ARG DOCKER_CLI_VERSION=29.10.2
ARG JQ_VERSION=1.8.2
ARG YQ_VERSION=4.55.1
ARG STARSHIP_VERSION=1.28.0
ARG PNPM_VERSION=12.30.1
ARG BUN_VERSION=1.4.5
ARG UV_VERSION=0.14.0
# sonarqube-cli tags carry no `v` prefix and use a 4-segment
# MAJOR.MINOR.PATCH.BUILD scheme (Renovate: loose versioning).
ARG SONARQUBE_CLI_VERSION=1.14.0.18819
ARG CLAUDE_CODE_VERSION=2.1.352
ARG CODEX_CLI_VERSION=0.179.0
ARG PI_CLI_VERSION=1.10.0
ARG CODEGRAPH_VERSION=1.6.7
ARG CF_CLI_VERSION=1.2.0
ARG WRANGLER_VERSION=4.176.0
ARG PYRIGHT_VERSION=1.1.414
ARG TYPESCRIPT_VERSION=7.1.2
ARG TYPESCRIPT_LANGUAGE_SERVER_VERSION=6.1.0
ARG TYPESCRIPT_TSSERVER_VERSION=6.0.3
ARG VUE_TYPESCRIPT_PLUGIN_VERSION=3.4.3
ARG GCLOUD_VERSION=596.0.1
ARG AZURE_CLI_VERSION=2.94.1
ARG OCI_VERSION=3.99.0
ARG PRE_COMMIT_VERSION=4.7.0
ARG GRAPHIFY_VERSION=0.9.131
ARG PLAYWRIGHT_VERSION=1.66.1
ARG PLAYWRIGHT_CLI_VERSION=0.1.27
ARG COMPOSE_VERSION=5.8.1
# Homebrew tags carry no `v` prefix — bare version.
ARG HOMEBREW_VERSION=7.0.21
ARG GO_VERSION=1.26.4
ARG GOPLS_VERSION=0.25.0
ARG GOIMPORTS_VERSION=0.54.0
ARG TINI_VERSION=0.19.0
ARG BAT_VERSION=0.27.0
ARG FD_VERSION=10.5.2
ARG EZA_VERSION=0.23.5
# eza: upstream ships aarch64-MUSL only as zip; we fall back to aarch64-GNU on
# arm64 (built on ubuntu-22.04, whose GLIBC is older than the base image's).
# amd64 stays MUSL.
# OMZ + plugins pinned by full 40-char SHA (abbreviated breaks `git fetch
# --depth=1`). Renovate keeps each at upstream HEAD.
ARG OMZ_COMMIT=00c141115932577ef6b619e18e9238bf3ffdb283
ARG ZSH_AUTOSUGGESTIONS_COMMIT=85919cd1ffa7d2d5412f6d3fe437ebdbeeec4fc5
ARG ZSH_SYNTAX_HIGHLIGHTING_COMMIT=0c549153c86faeac6078497c9c34a4abb11da001
ARG ZSH_COMPLETIONS_COMMIT=496e684ffa1bc6bb7f89aada79943a40f10b2a00
ARG FZF_TAB_COMMIT=24105b15714bfec37989ed5c5b6e60f572253019
ARG ZOXIDE_VERSION=0.11.0
ARG WORKTRUNK_VERSION=0.85.1
ARG SHELLCHECK_VERSION=0.12.0
# shellcheck: use the .tar.gz asset (slim base has no xz for the .xz build).
ARG SHFMT_VERSION=3.15.0

# Shared parent for the fetch-* stages: curl + CA bundle + git. tar/gzip/awk/
# sha256sum ship with the slim base. Children inherit the SHELL config.
#
# Pins http.version because `fetch-omz` and `fetch-brew` are the only stages that
# clone rather than curl a release artefact, and this git fails most of the
# requests protocol v2 makes to github over HTTP/2 — so without the pin the build
# does not complete. Do not drop it here on the grounds that the final stage has
# one: these stages run long before that layer.
# → docs/internals/image-build.md#system-git-settings
#
# Also installs `freeze-mtimes`, which every fetch stage runs as its last command.
# `COPY --link` folds mtime into the layer digest, and a downloaded artefact
# carries the wall-clock time of the build that fetched it — so without this the
# 28 COPY digests are stable only while BuildKit reuses the stage, and losing the
# registry cache republishes the whole image. Freezing mtimes makes the digests a
# function of content alone. It lives outside /out, so it never reaches the final
# image (fetch-stage convention). → docs/adr/0002, CONTEXT.md "Invalidation Floor"
#
# `freeze-git` is the same job for the two stages that ship a git checkout rather
# than an unpacked release artefact, where mtimes are not the only thing a clock
# reaches. Given a working-tree root it makes the repository a function of the
# commit it pins, and nothing else — Fetch Nondeterminism in CONTEXT.md.
#
# It names `--git-dir`/`--work-tree` rather than `-C`, and that is a correctness
# requirement, not a style: `git -C <dir>` *discovers* a repository by walking
# up, and the OMZ plugins live inside the OMZ working tree, so a plugin that
# failed to become a repository would silently get its parent repacked and
# read-tree'd in its place. Naming the directory makes that case fatal, as does
# refusing an empty argument list. The three normalisations:
#
#   * repack, so the pack is ours instead of whatever upload-pack chose to send.
#     A server-generated pack is outside our control by construction, and the
#     stage's whole claim is that its output follows from the pinned commit.
#     **`-F`, not `-f`** — measured, and the whole reason this helper exists.
#     `-f` only refuses the received *deltas*; every non-delta object is still
#     copied out of the source pack as compressed bytes, so two responses that
#     deflated the same blob differently produce two different packs. Under `-F`
#     the write order and the delta bases were already identical and only the
#     per-object compressed sizes moved, which is exactly what it re-does.
#     `pack.threads=1` removes the thread-count dependence of the delta search,
#     the explicit window/depth survive a config default moving, `-n` skips the
#     dumb-HTTP `objects/info/packs` this would otherwise add to the shipped
#     tree, and no bitmap is written.
#   * drop the reflog: every entry is a line with the wall clock in it. Git
#     recreates `logs/` on the next ref update (`core.logAllRefUpdates` defaults
#     on for a worktree), so nothing downstream loses anything.
#   * `read-tree` the index back from HEAD. A checkout's index caches the
#     ctime/mtime/inode of every file it wrote, none of which survive a second
#     build; reading it from the tree leaves those fields zeroed. The entries
#     are then stat-dirty, so the first `git status` in the container compares
#     content instead of trusting the cache, and reports the same clean tree.
#
# `.git` cannot simply be dropped from either stage instead: Homebrew *is* a git
# checkout, and `omz update` needs one too. Run it BEFORE the `chmod -R a+rwX`
# that makes the tree usable under any host UID — it writes the pack and the
# The node image, named once. Every stage that resolves an npm global tree has
# to run the same node as the final stage — a global node_modules is only valid
# on the runtime that resolved it — and `fetch-graphify` has the same coupling
# one layer down, because `pip --root` writes to a `dist-packages` path derived
# from the interpreter's own minor version. Both failures are silent at build
# time, so the agreement is structural here rather than asserted per stage:
# there is one reference, Renovate bumps it once, and
# `TestNodeStagesShareOneBaseImage` refuses a stage that names the image again.
# Its major is held in renovate.json to the one the CodeGraph bundle vendors —
# `fetch-codegraph` goes red on any other (ADR 0016).
FROM node:24-trixie-slim AS node-base

# index — and before `freeze-mtimes`, which stamps what it leaves behind.
FROM debian:trixie-slim AS fetch-base
SHELL ["/bin/bash", "-o", "pipefail", "-c"]
ARG DEBIAN_FRONTEND=noninteractive
RUN --mount=type=cache,target=/var/cache/apt,sharing=locked,id=fetch-apt-cache \
    --mount=type=cache,target=/var/lib/apt/lists,sharing=locked,id=fetch-apt-lists \
    set -eux; \
    rm -f /etc/apt/apt.conf.d/docker-clean; \
    apt-get update -qqy; \
    apt-get install -qqy --no-install-recommends ca-certificates curl git; \
    mkdir -p /out/usr/local/bin /out/usr/share/zsh/vendor-completions; \
    git config --system http.version HTTP/1.1; \
    printf '%s\n' '#!/bin/sh' 'set -eu' 'find /out -exec touch -h -d @1 {} +' \
      > /usr/local/bin/freeze-mtimes; \
    chmod 0755 /usr/local/bin/freeze-mtimes; \
    printf '%s\n' \
      '#!/bin/sh' \
      'set -eu' \
      '[ "$#" -gt 0 ] || { echo "freeze-git: no repository given" >&2; exit 1; }' \
      'for repo in "$@"; do' \
      '  git --git-dir="$repo/.git" --work-tree="$repo" -c pack.threads=1 repack -adFqn --window=10 --depth=50 --no-write-bitmap-index' \
      '  rm -rf "$repo/.git/logs"' \
      '  git --git-dir="$repo/.git" --work-tree="$repo" read-tree HEAD' \
      'done' \
      > /usr/local/bin/freeze-git; \
    chmod 0755 /usr/local/bin/freeze-git; \
    printf '%s\n' \
      '#!/bin/sh' \
      'set -eu' \
      '[ "$#" -gt 0 ] || { echo "prune-node-weight: no tree given" >&2; exit 1; }' \
      'find "$@" \' \
      '  -type d \( -name skills -o -name skill \) -prune -o \' \
      '  \( -type f \( -name "*.map" -o -name "*.md" -o -name "*.markdown" \' \
      '               -o -name "CHANGELOG*" -o -name "AUTHORS*" \) \' \
      '  -o -type d \( -name docs -o -name examples -o -name example \' \
      '               -o -name __tests__ -o -name .github \) \) \' \
      '  -prune -exec rm -rf {} +' \
      > /usr/local/bin/prune-node-weight; \
    chmod 0755 /usr/local/bin/prune-node-weight

# Zsh completions are generated by the stage that owns the tool, into
# /out/usr/share/zsh/vendor-completions/_<tool> and before `freeze-mtimes` — never in
# a shared tail RUN, which would pin every contributing COPY above it and lower
# the Invalidation Floor for all of them (ADR 0002). Same place the pre-built
# ones already came from (bat, fd, eza, brew). Fail-fast: a broken
# `completion zsh` subcommand fails the build, which is how the cf regression
# was caught. tofu/gcloud are deliberately absent — their OMZ plugins
# handle completion separately. `codex` generates its own inside `fetch-codex`,
# for the same reason as the rest; `pnpm` is the one that still generates its
# completion in the final stage, because it is the one CLI still installed
# there.

# kubectl
FROM fetch-base AS fetch-kubectl
ARG TARGETARCH
ARG KUBECTL_VERSION
RUN set -eux; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -O "https://dl.k8s.io/release/${KUBECTL_VERSION}/bin/linux/${TARGETARCH}/kubectl"; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o kubectl.sha256 \
        "https://dl.k8s.io/release/${KUBECTL_VERSION}/bin/linux/${TARGETARCH}/kubectl.sha256"; \
      echo "$(cat kubectl.sha256)  kubectl" | sha256sum -c -; \
      chmod +x kubectl; \
      mv kubectl /out/usr/local/bin/kubectl; \
      rm kubectl.sha256; \
      /out/usr/local/bin/kubectl version --client; \
      /out/usr/local/bin/kubectl completion zsh > /out/usr/share/zsh/vendor-completions/_kubectl; \
      freeze-mtimes

# kubectx + kubens (kubectl context/namespace switchers). Linux assets use
# GNU arch suffix (x86_64) — translate from Docker TARGETARCH.
FROM fetch-base AS fetch-kubectx
ARG TARGETARCH
ARG KUBECTX_VERSION
RUN set -eux; \
      case "${TARGETARCH}" in \
        amd64) KUBECTX_ARCH=x86_64;; \
        arm64) KUBECTX_ARCH=arm64;; \
        *) echo "Unsupported arch: ${TARGETARCH}" && exit 1;; \
      esac; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o /tmp/kubectx_checksums.txt \
        "https://github.com/ahmetb/kubectx/releases/download/v${KUBECTX_VERSION}/checksums.txt"; \
      for tool in kubectx kubens; do \
        TARBALL="${tool}_v${KUBECTX_VERSION}_linux_${KUBECTX_ARCH}.tar.gz"; \
        curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o "/tmp/${TARBALL}" \
          "https://github.com/ahmetb/kubectx/releases/download/v${KUBECTX_VERSION}/${TARBALL}"; \
        (cd /tmp && grep "${TARBALL}" kubectx_checksums.txt | sha256sum -c -); \
        tar -xzf "/tmp/${TARBALL}" -C /out/usr/local/bin "${tool}"; \
        chmod +x "/out/usr/local/bin/${tool}"; \
        rm "/tmp/${TARBALL}"; \
      done; \
      rm /tmp/kubectx_checksums.txt; \
      # Zsh completions live in the repo, NOT the tarball; binary has no
      # `completion zsh` subcommand. Fetch per-tag raw files. T-01-08-class
      # risk (HTTPS + tag pin, no per-file checksum upstream).
      for tool in kubectx kubens; do \
        curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 \
          -o "/out/usr/share/zsh/vendor-completions/_${tool}" \
          "https://raw.githubusercontent.com/ahmetb/kubectx/v${KUBECTX_VERSION}/completion/_${tool}.zsh"; \
      done; \
      /out/usr/local/bin/kubectx --version; \
      /out/usr/local/bin/kubens --version; \
      freeze-mtimes

# helm
FROM fetch-base AS fetch-helm
ARG TARGETARCH
ARG HELM_VERSION
RUN set -eux; \
      HELM_TARBALL="helm-${HELM_VERSION}-linux-${TARGETARCH}.tar.gz"; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o "/tmp/${HELM_TARBALL}" \
        "https://get.helm.sh/${HELM_TARBALL}"; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o /tmp/helm.sha256 \
        "https://get.helm.sh/${HELM_TARBALL}.sha256sum"; \
      cd /tmp && grep "${HELM_TARBALL}" helm.sha256 | sha256sum -c -; \
      tar -xzf "/tmp/${HELM_TARBALL}" -C /out/usr/local/bin "linux-${TARGETARCH}/helm" --strip-components=1; \
      rm "/tmp/${HELM_TARBALL}" /tmp/helm.sha256; \
      /out/usr/local/bin/helm version; \
      /out/usr/local/bin/helm completion zsh > /out/usr/share/zsh/vendor-completions/_helm; \
      freeze-mtimes

# tofu
FROM fetch-base AS fetch-tofu
ARG TARGETARCH
ARG TOFU_VERSION
RUN set -eux; \
      TOFU_TARBALL="tofu_${TOFU_VERSION}_linux_${TARGETARCH}.tar.gz"; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o "/tmp/${TOFU_TARBALL}" \
        "https://github.com/opentofu/opentofu/releases/download/v${TOFU_VERSION}/${TOFU_TARBALL}"; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o /tmp/tofu_SHA256SUMS \
        "https://github.com/opentofu/opentofu/releases/download/v${TOFU_VERSION}/tofu_${TOFU_VERSION}_SHA256SUMS"; \
      cd /tmp && grep "${TOFU_TARBALL}" tofu_SHA256SUMS | sha256sum -c -; \
      tar -xzf "/tmp/${TOFU_TARBALL}" -C /out/usr/local/bin tofu; \
      rm "/tmp/${TOFU_TARBALL}" /tmp/tofu_SHA256SUMS; \
      /out/usr/local/bin/tofu version; \
      freeze-mtimes

# gh
#
# Global Skills: each tool's agent skill is baked into
# /usr/local/share/toolbox/skills/<tool> by the stage that fetches the tool,
# from the same release (here the cli/cli tag of the bundled gh, plus the
# toolbox monitoring guidance), so Renovate moves skill and binary together.
# init.d copies it into the agents' skill roots only where it differs
# (toolbox_sync_skill); `test -s` fails the build when one comes out empty.
# Upstream's skill description says what it covers, not when to load it, so
# agents skipped it; the stage rewrites it trigger-first, and only over the
# upstream wording it was checked against: a new upstream wording fails the
# GH_VERSION bump for a human to review instead of being clobbered.
FROM fetch-base AS fetch-gh
ARG TARGETARCH
ARG GH_VERSION
RUN set -eux; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o /tmp/gh.tar.gz \
        "https://github.com/cli/cli/releases/download/v${GH_VERSION}/gh_${GH_VERSION}_linux_${TARGETARCH}.tar.gz"; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o /tmp/gh_checksums.txt \
        "https://github.com/cli/cli/releases/download/v${GH_VERSION}/gh_${GH_VERSION}_checksums.txt"; \
      grep "gh_${GH_VERSION}_linux_${TARGETARCH}.tar.gz" /tmp/gh_checksums.txt \
        | awk '{print $1"  /tmp/gh.tar.gz"}' | sha256sum -c -; \
      tar -xzf /tmp/gh.tar.gz -C /out/usr/local --strip-components=1 "gh_${GH_VERSION}_linux_${TARGETARCH}/bin/gh"; \
      rm /tmp/gh.tar.gz /tmp/gh_checksums.txt; \
      /out/usr/local/bin/gh --version; \
      /out/usr/local/bin/gh completion -s zsh > /out/usr/share/zsh/vendor-completions/_gh; \
      # gh resolves a remote skill repo over GraphQL, which needs a token:
      # install from the tag's source archive (no API call) instead.
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o /tmp/gh-src.tar.gz \
        "https://github.com/cli/cli/archive/refs/tags/v${GH_VERSION}.tar.gz"; \
      mkdir /tmp/gh-src; \
      tar -xzf /tmp/gh-src.tar.gz -C /tmp/gh-src --strip-components=1 "cli-${GH_VERSION}/skills/gh"; \
      /out/usr/local/bin/gh skill install /tmp/gh-src gh --from-local --dir /out/usr/local/share/toolbox/skills; \
      rm -rf /tmp/gh-src /tmp/gh-src.tar.gz; \
      grep -qxF 'description: Use for any GitHub task with `gh`, including issues, PRs, JSON output, pagination, search, `gh api`, attaching images or videos (`--attach`), discussions (`gh discussion`), issue artifacts (`gh issue artifact`), reading remote repo files (`gh repo read-file`/`read-dir`), issue types, sub-issues and blocked-by links, PR event streaming (`gh event`), auth status, and git worktrees.' \
        /out/usr/local/share/toolbox/skills/gh/SKILL.md \
        || { echo "fetch-gh: upstream changed the gh skill description; review the trigger rewrite. Found:" >&2; \
             grep '^description:' /out/usr/local/share/toolbox/skills/gh/SKILL.md >&2; exit 1; }; \
      sed -i '2,/^---$/{s/^description: /&Read before running any gh command. /;s/, and git worktrees\.$/, git worktrees, and watching CI runs and PR checks./}' \
        /out/usr/local/share/toolbox/skills/gh/SKILL.md; \
      printf '%s\n' \
        '' \
        '<!-- toolbox-gh-monitoring -->' \
        '## Watching checks (Toolbox)' \
        '' \
        'Use compact output and propagate the run'"'"'s exit status:' \
        '' \
        '```bash' \
        'gh run watch "$run_id" --repo "$repo" --compact --exit-status' \
        '```' \
        '' \
        'For a long watch, redirect output to a private log (`umask 077`) and report only' \
        'state transitions or the final result, rather than streaming every refresh into' \
        'the agent context. On failure, use `gh run view "$run_id" --repo "$repo" --log-failed`' \
        'and quote only the relevant, redacted failure lines. Verify that the checked' \
        'run'"'"'s `headSha` matches the pushed commit before declaring CI green.' \
        '' \
        '`gh pr checks <n> --watch` exits at once with "no checks reported" while the' \
        'checks of a fresh push are not registered yet. Find the runs with' \
        '`gh run list --commit "$sha"`, then `gh run watch` each one.' \
        '' \
        'Before pushing to a branch that already has a PR, check' \
        '`gh pr view "$branch" --json state -q .state`. A push to the branch of a' \
        '`MERGED` PR reaches no PR, and if it was squash-merged, none of its commits are' \
        'on the default branch (only their squashed copy): start a new branch from the default branch.' \
        >> /out/usr/local/share/toolbox/skills/gh/SKILL.md; \
      test -s /out/usr/local/share/toolbox/skills/gh/SKILL.md; \
      chmod -R a+rX /out/usr/local/share/toolbox; \
      freeze-mtimes

# glab
FROM fetch-base AS fetch-glab
ARG TARGETARCH
ARG GLAB_VERSION
RUN set -eux; \
      GLAB_TARBALL="glab_${GLAB_VERSION}_linux_${TARGETARCH}.tar.gz"; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o "/tmp/${GLAB_TARBALL}" \
        "https://gitlab.com/api/v4/projects/gitlab-org%2Fcli/packages/generic/glab/${GLAB_VERSION}/${GLAB_TARBALL}"; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o /tmp/glab_checksums.txt \
        "https://gitlab.com/api/v4/projects/gitlab-org%2Fcli/packages/generic/glab/${GLAB_VERSION}/checksums.txt"; \
      cd /tmp && grep "${GLAB_TARBALL}" glab_checksums.txt | sha256sum -c -; \
      install -d -m 0755 /out/usr/local/libexec; \
      tar -xzf "/tmp/${GLAB_TARBALL}" -C /out/usr/local/libexec bin/glab --strip-components=1; \
      rm "/tmp/${GLAB_TARBALL}" /tmp/glab_checksums.txt; \
      /out/usr/local/libexec/glab version; \
      /out/usr/local/libexec/glab completion -s zsh > /out/usr/share/zsh/vendor-completions/_glab; \
      /out/usr/local/libexec/glab skills install --path /out/usr/local/share/toolbox/skills; \
      test -s /out/usr/local/share/toolbox/skills/glab/SKILL.md; \
      chmod -R a+rX /out/usr/local/share/toolbox; \
      printf '%s\n' \
        '#!/bin/sh' \
        '# toolbox shim over /usr/local/libexec/glab — serializes glab across containers,' \
        '# because ~/.config/glab-cli is ONE host-shared RW mount and a concurrent OAuth' \
        '# refresh corrupts it. Rationale + failure mode: docs/internals/shell-start.md,' \
        '# "GitLab git credential helper (glab)". Invariants pinned by' \
        '# internal/build/glab_flock_shim_test.go — read it before editing this script.' \
        'set -u' \
        'REAL=/usr/local/libexec/glab' \
        '# Re-entrancy guard, load-bearing: the credential helper registered by' \
        '# init.d/60-glab.sh resolves through command -v, i.e. to THIS shim, so a glab' \
        '# process can invoke glab. flock is not recursive — without the guard that' \
        '# inner call would wait out the whole timeout behind its own parent.' \
        '[ -n "${TOOLBOX_GLAB_LOCKED:-}" ] && exec "$REAL" "$@"' \
        'TOOLBOX_GLAB_LOCKED=1' \
        'export TOOLBOX_GLAB_LOCKED' \
        '# Every path below must run glab EXACTLY ONCE: locked when it can, unlocked when' \
        '# it cannot. Never fail closed — a lock problem must not stop glab from running,' \
        '# and never run twice — a retry would repeat the side effects of a mutating' \
        '# command. HOME unset, a read-only config dir and a foreign-UID one all land on' \
        '# the unlocked path. The probe is a subshell, not `exec 9>`: POSIX makes a' \
        '# non-interactive shell EXIT when exec-with-only-redirections fails.' \
        'LOCK="${HOME:-}/.config/glab-cli/.toolbox-lock"' \
        'if [ -n "${HOME:-}" ] && mkdir -p "${LOCK%/*}" 2>/dev/null && ( : >>"$LOCK" ) 2>/dev/null; then' \
        '    # -w 10 then proceed unlocked: an interactive `glab auth login` holds the' \
        '    # lock for as long as the human takes, and wedging every other container' \
        '    # meanwhile is worse than the race being avoided. The lock is held on fd 9,' \
        '    # so it survives the exec and covers glab for its whole run.' \
        '    { flock -w 10 9 || :; exec "$REAL" "$@"; } 9>>"$LOCK"' \
        'fi' \
        'exec "$REAL" "$@"' \
        > /out/usr/local/bin/glab; \
      chmod 0755 /out/usr/local/bin/glab; \
      sh -n /out/usr/local/bin/glab; \
      freeze-mtimes

# gws (Google Workspace CLI). MUSL variant — static, so it does not depend on
# the base image's GLIBC keeping up with upstream's `-gnu` target. Runtime
# keyring knob (GOOGLE_WORKSPACE_CLI_KEYRING_BACKEND=file) is set in the final
# stage.
FROM fetch-base AS fetch-gws
ARG TARGETARCH
ARG GWS_VERSION
RUN set -eux; \
      case "${TARGETARCH}" in \
        amd64) GWS_ARCH=x86_64-unknown-linux-musl;; \
        arm64) GWS_ARCH=aarch64-unknown-linux-musl;; \
        *) echo "Unsupported arch: ${TARGETARCH}" && exit 1;; \
      esac; \
      GWS_TARBALL="google-workspace-cli-${GWS_ARCH}.tar.gz"; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o "/tmp/${GWS_TARBALL}" \
        "https://github.com/googleworkspace/cli/releases/download/v${GWS_VERSION}/${GWS_TARBALL}"; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o /tmp/gws.sha256 \
        "https://github.com/googleworkspace/cli/releases/download/v${GWS_VERSION}/${GWS_TARBALL}.sha256"; \
      cd /tmp && sha256sum -c gws.sha256; \
      tar -xzf "/tmp/${GWS_TARBALL}" -C /out/usr/local/bin --strip-components=1 ./gws; \
      chmod +x /out/usr/local/bin/gws; \
      rm "/tmp/${GWS_TARBALL}" /tmp/gws.sha256; \
      /out/usr/local/bin/gws --version; \
      freeze-mtimes

# worktrunk (`wt`, git worktree manager for parallel agents). MUSL static
# build, checksum verified against the per-asset .sha256 upstream publishes.
# Upstream ships only .tar.xz: xz-utils installed here stays out of the final
# image (fetch-stage convention). Only `wt` is kept — `git-wt` is the same
# binary under another name, for hosts where `wt` collides (Windows Terminal).
# The release's checksummed source archive also yields the canonical
# `skills/worktrunk` skill, baked as a Global Skill (see the gh stage).
# → docs/worktrunk.md
FROM fetch-base AS fetch-worktrunk
ARG DEBIAN_FRONTEND=noninteractive
ARG TARGETARCH
ARG WORKTRUNK_VERSION
RUN --mount=type=cache,target=/var/cache/apt,sharing=locked,id=fetch-apt-cache-worktrunk \
    --mount=type=cache,target=/var/lib/apt/lists,sharing=locked,id=fetch-apt-lists-worktrunk \
    set -eux; \
      apt-get update -qqy; \
      apt-get install -qqy --no-install-recommends xz-utils; \
      case "${TARGETARCH}" in \
        amd64) WT_ARCH=x86_64-unknown-linux-musl;; \
        arm64) WT_ARCH=aarch64-unknown-linux-musl;; \
        *) echo "Unsupported arch: ${TARGETARCH}" && exit 1;; \
      esac; \
      WT_TARBALL="worktrunk-${WT_ARCH}.tar.xz"; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o "/tmp/${WT_TARBALL}" \
        "https://github.com/max-sixty/worktrunk/releases/download/v${WORKTRUNK_VERSION}/${WT_TARBALL}"; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o /tmp/worktrunk.sha256 \
        "https://github.com/max-sixty/worktrunk/releases/download/v${WORKTRUNK_VERSION}/${WT_TARBALL}.sha256"; \
      cd /tmp && sha256sum -c worktrunk.sha256; \
      tar -xJf "/tmp/${WT_TARBALL}" -C /out/usr/local/bin --strip-components=1 "worktrunk-${WT_ARCH}/wt"; \
      chmod +x /out/usr/local/bin/wt; \
      rm "/tmp/${WT_TARBALL}" /tmp/worktrunk.sha256; \
      /out/usr/local/bin/wt --version; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o /tmp/source.tar.gz \
        "https://github.com/max-sixty/worktrunk/releases/download/v${WORKTRUNK_VERSION}/source.tar.gz"; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o /tmp/source.tar.gz.sha256 \
        "https://github.com/max-sixty/worktrunk/releases/download/v${WORKTRUNK_VERSION}/source.tar.gz.sha256"; \
      cd /tmp && sha256sum -c source.tar.gz.sha256; \
      mkdir -p /out/usr/local/share/toolbox/skills; \
      tar -xzf /tmp/source.tar.gz -C /out/usr/local/share/toolbox/skills --strip-components=2 \
        "worktrunk-${WORKTRUNK_VERSION}/skills/worktrunk"; \
      test -s /out/usr/local/share/toolbox/skills/worktrunk/SKILL.md; \
      chmod -R a+rX /out/usr/local/share/toolbox; \
      rm /tmp/source.tar.gz /tmp/source.tar.gz.sha256; \
      freeze-mtimes

# atuin (SQLite-backed Ctrl-R). MUSL — same GLIBC independence as gws.
FROM fetch-base AS fetch-atuin
ARG TARGETARCH
ARG ATUIN_VERSION
RUN set -eux; \
      case "${TARGETARCH}" in \
        amd64) ATUIN_ARCH=x86_64-unknown-linux-musl;; \
        arm64) ATUIN_ARCH=aarch64-unknown-linux-musl;; \
        *) echo "Unsupported arch: ${TARGETARCH}" && exit 1;; \
      esac; \
      ATUIN_TARBALL="atuin-${ATUIN_ARCH}.tar.gz"; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o "/tmp/${ATUIN_TARBALL}" \
        "https://github.com/atuinsh/atuin/releases/download/v${ATUIN_VERSION}/${ATUIN_TARBALL}"; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o /tmp/atuin.sha256 \
        "https://github.com/atuinsh/atuin/releases/download/v${ATUIN_VERSION}/${ATUIN_TARBALL}.sha256"; \
      cd /tmp && sha256sum -c atuin.sha256; \
      tar -xzf "/tmp/${ATUIN_TARBALL}" -C /out/usr/local/bin --strip-components=1 \
        "atuin-${ATUIN_ARCH}/atuin"; \
      chmod +x /out/usr/local/bin/atuin; \
      rm "/tmp/${ATUIN_TARBALL}" /tmp/atuin.sha256; \
      /out/usr/local/bin/atuin --version; \
      freeze-mtimes

# Docker CLI standalone. No upstream .sha256 — T-01-08 accepted risk
# (HTTPS + version pin only).
FROM fetch-base AS fetch-docker
ARG DEBIAN_FRONTEND=noninteractive
ARG TARGETARCH
ARG DOCKER_CLI_VERSION
# Per-stage apt cache id — see fetch-bun.
RUN --mount=type=cache,target=/var/cache/apt,sharing=locked,id=fetch-apt-cache-docker \
    --mount=type=cache,target=/var/lib/apt/lists,sharing=locked,id=fetch-apt-lists-docker \
    set -eux; \
      case "${TARGETARCH}" in amd64) DOCKER_ARCH=x86_64;; arm64) DOCKER_ARCH=aarch64;; *) DOCKER_ARCH=${TARGETARCH};; esac; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o /tmp/docker.tgz \
        "https://download.docker.com/linux/static/stable/${DOCKER_ARCH}/docker-${DOCKER_CLI_VERSION}.tgz"; \
      tar -xzf /tmp/docker.tgz -C /out/usr/local/bin --strip-components=1 docker/docker; \
      rm /tmp/docker.tgz; \
      # The survey behind ADR 0016 found upstream ships almost every large
      # binary in this image already stripped. This is the one exception that
      # can be acted on: a third of it is a symbol table nothing in the image
      # reads, and the strip happens in the stage that fetched it, before the
      # COPY --link. (The other unstripped one, the base image's own node, is
      # in a layer this build did not create — stripping it there would copy
      # the binary up and make the image bigger. ADR 0016.) Go keeps panic
      # file:line in pclntab, which strip does not touch. binutils is installed
      # here and not in fetch-base on purpose — every fetch stage derives from
      # fetch-base, so a package added there moves all of them (ADR 0002).
      apt-get update -qqy; \
      apt-get install -qqy --no-install-recommends binutils; \
      strip --strip-unneeded /out/usr/local/bin/docker; \
      /out/usr/local/bin/docker --version; \
      /out/usr/local/bin/docker completion zsh > /out/usr/share/zsh/vendor-completions/_docker; \
      freeze-mtimes

# Docker Compose plugin for the static docker CLI.
FROM fetch-base AS fetch-compose
ARG TARGETARCH
ARG COMPOSE_VERSION
RUN set -eux; \
      case "${TARGETARCH}" in \
        amd64) COMPOSE_ARCH=x86_64;; \
        arm64) COMPOSE_ARCH=aarch64;; \
        *) echo "Unsupported arch: ${TARGETARCH}" && exit 1;; \
      esac; \
      COMPOSE_BIN="docker-compose-linux-${COMPOSE_ARCH}"; \
      install -d -m 0755 /out/usr/local/libexec/docker/cli-plugins; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o /out/usr/local/libexec/docker/cli-plugins/docker-compose \
        "https://github.com/docker/compose/releases/download/v${COMPOSE_VERSION}/${COMPOSE_BIN}"; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o /tmp/compose.sha256 \
        "https://github.com/docker/compose/releases/download/v${COMPOSE_VERSION}/${COMPOSE_BIN}.sha256"; \
      EXPECTED=$(awk '{print $1}' /tmp/compose.sha256); \
      echo "${EXPECTED}  /out/usr/local/libexec/docker/cli-plugins/docker-compose" | sha256sum -c -; \
      chmod +x /out/usr/local/libexec/docker/cli-plugins/docker-compose; \
      rm /tmp/compose.sha256; \
      /out/usr/local/libexec/docker/cli-plugins/docker-compose version; \
      freeze-mtimes

# starship
FROM fetch-base AS fetch-starship
ARG TARGETARCH
ARG STARSHIP_VERSION
RUN set -eux; \
      case "${TARGETARCH}" in \
        amd64) STARSHIP_TARBALL="starship-x86_64-unknown-linux-gnu.tar.gz";; \
        arm64) STARSHIP_TARBALL="starship-aarch64-unknown-linux-musl.tar.gz";; \
        *) echo "Unsupported arch: ${TARGETARCH}" && exit 1;; \
      esac; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o /tmp/starship.tar.gz \
        "https://github.com/starship/starship/releases/download/v${STARSHIP_VERSION}/${STARSHIP_TARBALL}"; \
      tar -xzf /tmp/starship.tar.gz -C /out/usr/local/bin starship; \
      rm /tmp/starship.tar.gz; \
      /out/usr/local/bin/starship --version; \
      /out/usr/local/bin/starship completions zsh > /out/usr/share/zsh/vendor-completions/_starship; \
      freeze-mtimes

# jq
FROM fetch-base AS fetch-jq
ARG TARGETARCH
ARG JQ_VERSION
RUN set -eux; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o /out/usr/local/bin/jq \
        "https://github.com/jqlang/jq/releases/download/jq-${JQ_VERSION}/jq-linux-${TARGETARCH}"; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o /tmp/jq_sha256 \
        "https://github.com/jqlang/jq/releases/download/jq-${JQ_VERSION}/sha256sum.txt"; \
      grep "jq-linux-${TARGETARCH}$" /tmp/jq_sha256 \
        | awk '{print $1"  /out/usr/local/bin/jq"}' | sha256sum -c -; \
      chmod +x /out/usr/local/bin/jq; \
      rm /tmp/jq_sha256; \
      /out/usr/local/bin/jq --version; \
      freeze-mtimes

# yq. Checksums file has 31 hash algorithms per row; SHA-256 is column $19.
FROM fetch-base AS fetch-yq
ARG TARGETARCH
ARG YQ_VERSION
RUN set -eux; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o /out/usr/local/bin/yq \
        "https://github.com/mikefarah/yq/releases/download/v${YQ_VERSION}/yq_linux_${TARGETARCH}"; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o /tmp/yq_checksums \
        "https://github.com/mikefarah/yq/releases/download/v${YQ_VERSION}/checksums"; \
      EXPECTED=$(grep "^yq_linux_${TARGETARCH} " /tmp/yq_checksums | awk '{print $19}'); \
      test -n "${EXPECTED}" || { echo "ERROR: SHA-256 hash not found in checksums file"; exit 1; }; \
      echo "${EXPECTED}  /out/usr/local/bin/yq" | sha256sum -c -; \
      chmod +x /out/usr/local/bin/yq; \
      rm /tmp/yq_checksums; \
      /out/usr/local/bin/yq --version; \
      /out/usr/local/bin/yq shell-completion zsh > /out/usr/share/zsh/vendor-completions/_yq; \
      freeze-mtimes

# bat (pretty cat).
FROM fetch-base AS fetch-bat
ARG TARGETARCH
ARG BAT_VERSION
RUN set -eux; \
      case "${TARGETARCH}" in \
        amd64) BAT_ARCH=x86_64-unknown-linux-gnu;; \
        arm64) BAT_ARCH=aarch64-unknown-linux-gnu;; \
        *) echo "Unsupported arch: ${TARGETARCH}" && exit 1;; \
      esac; \
      BAT_TARBALL="bat-v${BAT_VERSION}-${BAT_ARCH}.tar.gz"; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o "/tmp/${BAT_TARBALL}" \
        "https://github.com/sharkdp/bat/releases/download/v${BAT_VERSION}/${BAT_TARBALL}"; \
      tar -xzf "/tmp/${BAT_TARBALL}" -C /out/usr/local/bin --strip-components=1 \
        "bat-v${BAT_VERSION}-${BAT_ARCH}/bat"; \
      chmod +x /out/usr/local/bin/bat; \
      # bat has no `completion zsh` subcommand — ship the upstream static file.
      tar -xzf "/tmp/${BAT_TARBALL}" -C /tmp --strip-components=2 \
        "bat-v${BAT_VERSION}-${BAT_ARCH}/autocomplete/bat.zsh"; \
      mv /tmp/bat.zsh /out/usr/share/zsh/vendor-completions/_bat; \
      rm "/tmp/${BAT_TARBALL}"; \
      /out/usr/local/bin/bat --version; \
      freeze-mtimes

# fd (find replacement). MUSL both arches.
FROM fetch-base AS fetch-fd
ARG TARGETARCH
ARG FD_VERSION
RUN set -eux; \
      case "${TARGETARCH}" in \
        amd64) FD_ARCH=x86_64-unknown-linux-musl;; \
        arm64) FD_ARCH=aarch64-unknown-linux-musl;; \
        *) echo "Unsupported arch: ${TARGETARCH}" && exit 1;; \
      esac; \
      FD_TARBALL="fd-v${FD_VERSION}-${FD_ARCH}.tar.gz"; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o "/tmp/${FD_TARBALL}" \
        "https://github.com/sharkdp/fd/releases/download/v${FD_VERSION}/${FD_TARBALL}"; \
      tar -xzf "/tmp/${FD_TARBALL}" -C /out/usr/local/bin --strip-components=1 \
        "fd-v${FD_VERSION}-${FD_ARCH}/fd"; \
      chmod +x /out/usr/local/bin/fd; \
      # fd ships a pre-generated _fd zsh completion in the tarball — same
      # convention as bat. No `completion zsh` subcommand on fd itself.
      tar -xzf "/tmp/${FD_TARBALL}" -C /tmp --strip-components=2 \
        "fd-v${FD_VERSION}-${FD_ARCH}/autocomplete/_fd"; \
      mv /tmp/_fd /out/usr/share/zsh/vendor-completions/_fd; \
      rm "/tmp/${FD_TARBALL}"; \
      /out/usr/local/bin/fd --version; \
      freeze-mtimes

# eza (ls replacement). amd64 MUSL, arm64 GNU (no upstream aarch64-musl tar).
# Completions ship in a separate arch-independent tarball; extract `_eza` in
# the same RUN so a Renovate bump of EZA_VERSION invalidates both atomically.
FROM fetch-base AS fetch-eza
ARG TARGETARCH
ARG EZA_VERSION
RUN set -eux; \
      case "${TARGETARCH}" in \
        amd64) EZA_ARCH=x86_64-unknown-linux-musl;; \
        arm64) EZA_ARCH=aarch64-unknown-linux-gnu;; \
        *) echo "Unsupported arch: ${TARGETARCH}" && exit 1;; \
      esac; \
      EZA_TARBALL="eza_${EZA_ARCH}.tar.gz"; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o "/tmp/${EZA_TARBALL}" \
        "https://github.com/eza-community/eza/releases/download/v${EZA_VERSION}/${EZA_TARBALL}"; \
      tar -xzf "/tmp/${EZA_TARBALL}" -C /out/usr/local/bin ./eza; \
      chmod +x /out/usr/local/bin/eza; \
      rm "/tmp/${EZA_TARBALL}"; \
      EZA_COMPLETIONS_TARBALL="completions-${EZA_VERSION}.tar.gz"; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o "/tmp/${EZA_COMPLETIONS_TARBALL}" \
        "https://github.com/eza-community/eza/releases/download/v${EZA_VERSION}/${EZA_COMPLETIONS_TARBALL}"; \
      tar -xzf "/tmp/${EZA_COMPLETIONS_TARBALL}" -C /tmp \
        "./target/completions-${EZA_VERSION}/_eza"; \
      mv "/tmp/target/completions-${EZA_VERSION}/_eza" /out/usr/share/zsh/vendor-completions/_eza; \
      rm -rf "/tmp/${EZA_COMPLETIONS_TARBALL}" /tmp/target; \
      /out/usr/local/bin/eza --version; \
      freeze-mtimes

# shellcheck (shell linter). Static binary, .tar.gz (slim base has no xz).
# No shipped completion.
FROM fetch-base AS fetch-shellcheck
ARG TARGETARCH
ARG SHELLCHECK_VERSION
RUN set -eux; \
      case "${TARGETARCH}" in \
        amd64) SC_ARCH=x86_64;; \
        arm64) SC_ARCH=aarch64;; \
        *) echo "Unsupported arch: ${TARGETARCH}" && exit 1;; \
      esac; \
      SC_TARBALL="shellcheck-v${SHELLCHECK_VERSION}.linux.${SC_ARCH}.tar.gz"; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o "/tmp/${SC_TARBALL}" \
        "https://github.com/koalaman/shellcheck/releases/download/v${SHELLCHECK_VERSION}/${SC_TARBALL}"; \
      tar -xzf "/tmp/${SC_TARBALL}" -C /out/usr/local/bin --strip-components=1 \
        "shellcheck-v${SHELLCHECK_VERSION}/shellcheck"; \
      chmod +x /out/usr/local/bin/shellcheck; \
      rm "/tmp/${SC_TARBALL}"; \
      /out/usr/local/bin/shellcheck --version; \
      freeze-mtimes

# shfmt (shell formatter). Single static binary.
FROM fetch-base AS fetch-shfmt
ARG TARGETARCH
ARG SHFMT_VERSION
RUN set -eux; \
      case "${TARGETARCH}" in \
        amd64|arm64) ;; \
        *) echo "Unsupported arch: ${TARGETARCH}" && exit 1;; \
      esac; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o /tmp/shfmt \
        "https://github.com/mvdan/sh/releases/download/v${SHFMT_VERSION}/shfmt_v${SHFMT_VERSION}_linux_${TARGETARCH}"; \
      install -m 0755 /tmp/shfmt /out/usr/local/bin/shfmt; \
      rm /tmp/shfmt; \
      /out/usr/local/bin/shfmt --version; \
      freeze-mtimes

# bun. GLIBC variant (NOT -musl) — bun's musl build is dynamically linked
# against /lib/ld-musl-x86_64.so.1, which Debian doesn't ship → ENOENT.
# Bun's GLIBC build targets a GLIBC far older than the base image's. Opposite
# rationale vs gws/atuin/zoxide. ~/.bun bound via mountplan defaults.
# unzip installed here stays out of the final image (fetch-stage convention).
FROM fetch-base AS fetch-bun
ARG DEBIAN_FRONTEND=noninteractive
ARG TARGETARCH
ARG BUN_VERSION
# Per-stage apt cache id: a shared `sharing=locked` id would serialize the
# apt phases of the parallel fetch stages (bun/go/gcloud) on one lock.
RUN --mount=type=cache,target=/var/cache/apt,sharing=locked,id=fetch-apt-cache-bun \
    --mount=type=cache,target=/var/lib/apt/lists,sharing=locked,id=fetch-apt-lists-bun \
    set -eux; \
      apt-get update -qqy; \
      apt-get install -qqy --no-install-recommends unzip; \
      case "${TARGETARCH}" in \
        amd64) BUN_ARCH=x64;; \
        arm64) BUN_ARCH=aarch64;; \
        *) echo "Unsupported arch: ${TARGETARCH}" && exit 1;; \
      esac; \
      BUN_DIR="bun-linux-${BUN_ARCH}"; \
      BUN_ZIP="${BUN_DIR}.zip"; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o "/tmp/${BUN_ZIP}" \
        "https://github.com/oven-sh/bun/releases/download/bun-v${BUN_VERSION}/${BUN_ZIP}"; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o /tmp/bun_SHASUMS256.txt \
        "https://github.com/oven-sh/bun/releases/download/bun-v${BUN_VERSION}/SHASUMS256.txt"; \
      cd /tmp && grep "${BUN_ZIP}" bun_SHASUMS256.txt | sha256sum -c -; \
      unzip -q "/tmp/${BUN_ZIP}" -d /tmp/; \
      mv "/tmp/${BUN_DIR}/bun" /out/usr/local/bin/bun; \
      chmod +x /out/usr/local/bin/bun; \
      # Absolute symlink — dangling inside this stage, valid in the final image.
      ln -sf /usr/local/bin/bun /out/usr/local/bin/bunx; \
      rm -rf "/tmp/${BUN_ZIP}" /tmp/bun_SHASUMS256.txt "/tmp/${BUN_DIR}"; \
      /out/usr/local/bin/bun --version; \
      freeze-mtimes

# uv (Python package manager). Pinned tarball install, SHA256 from upstream.
FROM fetch-base AS fetch-uv
ARG TARGETARCH
ARG UV_VERSION
RUN set -eux; \
      case "${TARGETARCH}" in \
        amd64) UV_ARCH=x86_64-unknown-linux-gnu;; \
        arm64) UV_ARCH=aarch64-unknown-linux-gnu;; \
        *) echo "Unsupported arch: ${TARGETARCH}" && exit 1;; \
      esac; \
      UV_TARBALL="uv-${UV_ARCH}.tar.gz"; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o "/tmp/${UV_TARBALL}" \
        "https://github.com/astral-sh/uv/releases/download/${UV_VERSION}/${UV_TARBALL}"; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o /tmp/uv.sha256 \
        "https://github.com/astral-sh/uv/releases/download/${UV_VERSION}/${UV_TARBALL}.sha256"; \
      EXPECTED=$(awk '{print $1}' /tmp/uv.sha256); \
      echo "${EXPECTED}  /tmp/${UV_TARBALL}" | sha256sum -c -; \
      tar -xzf "/tmp/${UV_TARBALL}" -C /out/usr/local/bin --strip-components=1 \
        "uv-${UV_ARCH}/uv" "uv-${UV_ARCH}/uvx"; \
      rm "/tmp/${UV_TARBALL}" /tmp/uv.sha256; \
      /out/usr/local/bin/uv --version; \
      /out/usr/local/bin/uv generate-shell-completion zsh > /out/usr/share/zsh/vendor-completions/_uv; \
      freeze-mtimes

# sonar (SonarQube CLI). Bun-compiled single binary from the SonarSource CDN —
# the GitHub releases carry no assets. Per-file .sha256 published alongside
# (bare hex digest, no filename column). glibc-dynamic (min 2.17, libsecret
# loaded lazily via dlopen), fine on the base image; no musl build exists.
FROM fetch-base AS fetch-sonar
ARG TARGETARCH
ARG SONARQUBE_CLI_VERSION
RUN set -eux; \
      case "${TARGETARCH}" in \
        amd64) SONAR_ARCH=x86-64;; \
        arm64) SONAR_ARCH=arm64;; \
        *) echo "Unsupported arch: ${TARGETARCH}" && exit 1;; \
      esac; \
      SONAR_BIN="sonarqube-cli-${SONARQUBE_CLI_VERSION}-linux-${SONAR_ARCH}.bin"; \
      SONAR_URL="https://binaries.sonarsource.com/Distribution/sonarqube-cli/${SONARQUBE_CLI_VERSION}/linux"; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o "/tmp/${SONAR_BIN}" \
        "${SONAR_URL}/${SONAR_BIN}"; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o /tmp/sonar.sha256 \
        "${SONAR_URL}/${SONAR_BIN}.sha256"; \
      echo "$(cat /tmp/sonar.sha256)  /tmp/${SONAR_BIN}" | sha256sum -c -; \
      install -m 0755 "/tmp/${SONAR_BIN}" /out/usr/local/bin/sonar; \
      rm "/tmp/${SONAR_BIN}" /tmp/sonar.sha256; \
      /out/usr/local/bin/sonar --version; \
      freeze-mtimes

# zoxide. SHA256 from build-arg literal (no upstream checksum file). MUSL
# both arches (upstream only ships musl for arm64).
FROM fetch-base AS fetch-zoxide
ARG TARGETARCH
ARG ZOXIDE_VERSION
RUN set -eux; \
      case "${TARGETARCH}" in \
        amd64) ZOXIDE_ARCH=x86_64-unknown-linux-musl;; \
        arm64) ZOXIDE_ARCH=aarch64-unknown-linux-musl;; \
        *) echo "Unsupported arch: ${TARGETARCH}" && exit 1;; \
      esac; \
      ZOXIDE_TARBALL="zoxide-${ZOXIDE_VERSION}-${ZOXIDE_ARCH}.tar.gz"; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o "/tmp/${ZOXIDE_TARBALL}" \
        "https://github.com/ajeetdsouza/zoxide/releases/download/v${ZOXIDE_VERSION}/${ZOXIDE_TARBALL}"; \
      tar -xzf "/tmp/${ZOXIDE_TARBALL}" -C /out/usr/local/bin zoxide; \
      chmod +x /out/usr/local/bin/zoxide; \
      rm "/tmp/${ZOXIDE_TARBALL}"; \
      /out/usr/local/bin/zoxide --version; \
      freeze-mtimes

# herdr (agent multiplexer TUI — detachable panes running AI agents).
# Single static Rust binary; upstream publishes no checksum file, so this
# follows the docker-CLI accepted-risk pattern (T-01-08): version pin + HTTPS
# only. Arch tokens are x86_64 / aarch64 (not amd64 / arm64).
FROM fetch-base AS fetch-herdr
ARG TARGETARCH
ARG HERDR_VERSION
RUN set -eux; \
      case "${TARGETARCH}" in \
        amd64) HERDR_ARCH=x86_64;; \
        arm64) HERDR_ARCH=aarch64;; \
        *) echo "Unsupported arch: ${TARGETARCH}" && exit 1;; \
      esac; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o /out/usr/local/bin/herdr \
        "https://github.com/ogulcancelik/herdr/releases/download/v${HERDR_VERSION}/herdr-linux-${HERDR_ARCH}"; \
      chmod +x /out/usr/local/bin/herdr; \
      /out/usr/local/bin/herdr --version; \
      /out/usr/local/bin/herdr completion zsh > /out/usr/share/zsh/vendor-completions/_herdr; \
      mkdir -p /out/usr/local/share/toolbox/skills/herdr; \
      /out/usr/local/bin/herdr --skill > /out/usr/local/share/toolbox/skills/herdr/SKILL.md; \
      test -s /out/usr/local/share/toolbox/skills/herdr/SKILL.md; \
      chmod -R a+rX /out/usr/local/share/toolbox; \
      freeze-mtimes

# tini PID-1. CMD is `sleep infinity` (not a shell) — interactive shells
# ignore SIGTERM when owning the TTY, blocking `docker stop` until SIGKILL.
# tini -g forwards signals to the whole process group.
FROM fetch-base AS fetch-tini
ARG TARGETARCH
ARG TINI_VERSION
RUN set -eux; \
    mkdir -p /out/usr/bin; \
    curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o /out/usr/bin/tini \
      "https://github.com/krallin/tini/releases/download/v${TINI_VERSION}/tini-static-${TARGETARCH}"; \
    curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o /tmp/tini.sha256sum \
      "https://github.com/krallin/tini/releases/download/v${TINI_VERSION}/tini-static-${TARGETARCH}.sha256sum"; \
    EXPECTED=$(awk '{print $1}' /tmp/tini.sha256sum); \
    echo "${EXPECTED}  /out/usr/bin/tini" | sha256sum -c -; \
    chmod +x /out/usr/bin/tini; \
    rm /tmp/tini.sha256sum; \
    /out/usr/bin/tini --version; \
    freeze-mtimes

# Go toolchain + gopls + goimports.
#   -ldflags="-s -w" strips debug + symtab (~30% smaller).
#   HOME=/tmp/go-install scoped to this RUN; the toolchain untars straight
#   into /out and runs from there (GOROOT is inferred from the binary path).
#   SHA256: go.dev/dl/<file>.sha256 redirects to HTML — pull from JSON index
#   (jq installed in-stage; stays out of the final image, which gets its own
#   jq from fetch-jq).
FROM fetch-base AS fetch-go
ARG DEBIAN_FRONTEND=noninteractive
ARG TARGETARCH
ARG GO_VERSION
ARG GOPLS_VERSION
ARG GOIMPORTS_VERSION
# Per-stage apt cache id — see fetch-bun.
RUN --mount=type=cache,target=/var/cache/apt,sharing=locked,id=fetch-apt-cache-go \
    --mount=type=cache,target=/var/lib/apt/lists,sharing=locked,id=fetch-apt-lists-go \
    set -eux; \
      apt-get update -qqy; \
      apt-get install -qqy --no-install-recommends jq; \
      GO_TARBALL="go${GO_VERSION}.linux-${TARGETARCH}.tar.gz"; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o "/tmp/${GO_TARBALL}" \
        "https://go.dev/dl/${GO_TARBALL}"; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 "https://go.dev/dl/?mode=json&include=all" \
        -o /tmp/go_dl_index.json; \
      EXPECTED=$(jq -r --arg f "${GO_TARBALL}" \
        '.[].files[]? | select(.filename == $f) | .sha256' \
        /tmp/go_dl_index.json | head -n1); \
      test -n "${EXPECTED}" || { echo "ERROR: SHA-256 hash not found for ${GO_TARBALL} in go.dev index"; exit 1; }; \
      echo "${EXPECTED}  /tmp/${GO_TARBALL}" | sha256sum -c -; \
      tar -C /out/usr/local -xzf "/tmp/${GO_TARBALL}"; \
      rm "/tmp/${GO_TARBALL}" /tmp/go_dl_index.json; \
      # gopls + goimports live in different modules — `go install` invoked twice.
        HOME=/tmp/go-install \
        GOPATH=/tmp/go-install \
        GOCACHE=/tmp/go-install/cache \
        GOMODCACHE=/tmp/go-install/pkg/mod \
        GOBIN=/out/usr/local/bin \
        /out/usr/local/go/bin/go install -ldflags="-s -w" \
          "golang.org/x/tools/gopls@v${GOPLS_VERSION}"; \
        /out/usr/local/bin/gopls version; \
        HOME=/tmp/go-install \
        GOPATH=/tmp/go-install \
        GOCACHE=/tmp/go-install/cache \
        GOMODCACHE=/tmp/go-install/pkg/mod \
        GOBIN=/out/usr/local/bin \
        /out/usr/local/go/bin/go install -ldflags="-s -w" \
          "golang.org/x/tools/cmd/goimports@v${GOIMPORTS_VERSION}"; \
        # goimports needs `go` on PATH to do anything useful; the final image
        # gets that via ENV PATH. Presence check only here — smoke-test.sh
        # runs the functional check.
        test -x /out/usr/local/bin/goimports; \
      rm -rf /tmp/go-install; \
      rm -rf /out/usr/local/go/test /out/usr/local/go/api /out/usr/local/go/doc /out/usr/local/go/misc; \
      find /out/usr/local/go/src -name '*_test.go' -delete; \
      find /out/usr/local/go/src -type d -name testdata -prune -exec rm -rf {} +; \
      /out/usr/local/go/bin/go version; \
      freeze-mtimes

# Agent guardrails hook (→ docs/internals/image-build.md#agent-guardrails),
# built from guardrails/ with the toolchain fetch-go ships, so it moves with
# go.mod's toolchain directive. Standard library only, hence GOPROXY=off: the
# build never downloads. The last two lines run it: exit 2 on `git commit -a`.
FROM fetch-base AS fetch-guardrails
COPY --link --from=fetch-go /out/usr/local/go /usr/local/go
COPY --link guardrails/ /src/guardrails/
RUN set -eux; \
      cd /src/guardrails; \
      export HOME=/tmp/go-build GOCACHE=/tmp/go-build/cache GOPROXY=off GOTOOLCHAIN=local GOFLAGS=-buildvcs=false CGO_ENABLED=0; \
      /usr/local/go/bin/go mod init toolbox-guardrails; \
      mkdir -p /out/usr/local/lib/toolbox; \
      /usr/local/go/bin/go build -trimpath -ldflags="-s -w" -o /out/usr/local/lib/toolbox/agent-guardrails .; \
      rm -rf /tmp/go-build; \
      rc=0; printf '{"tool_input":{"command":"git commit -a"}}' | /out/usr/local/lib/toolbox/agent-guardrails 2>/dev/null || rc=$?; \
      test "$rc" -eq 2; \
      freeze-mtimes

# gcloud. No per-version SHA256 file upstream — T-01-08 accepted risk.
# The SDK is relocatable: extracted into /out/opt and driven from there
# (components install included). python3 installed in-stage; the final image
# provides python3 from its own base apt layer. Symlinks point at the final
# /opt path — dangling inside this stage, valid after COPY.
FROM fetch-base AS fetch-gcloud
ARG DEBIAN_FRONTEND=noninteractive
ARG TARGETARCH
ARG GCLOUD_VERSION
# Per-stage apt cache id — see fetch-bun.
RUN --mount=type=cache,target=/var/cache/apt,sharing=locked,id=fetch-apt-cache-gcloud \
    --mount=type=cache,target=/var/lib/apt/lists,sharing=locked,id=fetch-apt-lists-gcloud \
    set -eux; \
      apt-get update -qqy; \
      apt-get install -qqy --no-install-recommends python3; \
      case "${TARGETARCH}" in \
        amd64) GCLOUD_ARCH=x86_64;; \
        arm64) GCLOUD_ARCH=arm;; \
        *) echo "Unsupported arch: ${TARGETARCH}" && exit 1;; \
      esac; \
      GCLOUD_TARBALL="google-cloud-cli-${GCLOUD_VERSION}-linux-${GCLOUD_ARCH}.tar.gz"; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 -o "/tmp/${GCLOUD_TARBALL}" \
        "https://dl.google.com/dl/cloudsdk/channels/rapid/downloads/${GCLOUD_TARBALL}"; \
      mkdir -p /out/opt; \
      tar -xzf "/tmp/${GCLOUD_TARBALL}" -C /out/opt; \
      rm "/tmp/${GCLOUD_TARBALL}"; \
      /out/opt/google-cloud-sdk/bin/gcloud components install gke-gcloud-auth-plugin --quiet; \
      ln -s /opt/google-cloud-sdk/bin/gcloud /out/usr/local/bin/gcloud; \
      ln -s /opt/google-cloud-sdk/bin/gsutil /out/usr/local/bin/gsutil; \
      ln -s /opt/google-cloud-sdk/bin/bq /out/usr/local/bin/bq; \
      ln -s /opt/google-cloud-sdk/bin/gke-gcloud-auth-plugin /out/usr/local/bin/gke-gcloud-auth-plugin; \
      /out/opt/google-cloud-sdk/bin/gcloud --version; \
      /out/opt/google-cloud-sdk/bin/gke-gcloud-auth-plugin --version; \
      # Size trim. Keeps gcloud/gsutil/bq/gke-gcloud-auth-plugin functional.
      find /out/opt/google-cloud-sdk -type d -name __pycache__ -prune -exec rm -rf {} + 2>/dev/null || true; \
      find /out/opt/google-cloud-sdk -type f -name '*.pyc' -delete 2>/dev/null || true; \
      find /out/opt/google-cloud-sdk -type d \( -name tests -o -name test \) -prune -exec rm -rf {} + 2>/dev/null || true; \
      find /out/opt/google-cloud-sdk -type f \( -name '*.md' -o -name '*.markdown' -o -name 'CHANGELOG*' -o -name 'README*' \) -delete 2>/dev/null || true; \
      rm -rf /out/opt/google-cloud-sdk/platform/bundledpythonunix 2>/dev/null || true; \
      rm -rf /out/opt/google-cloud-sdk/platform/anthoscli 2>/dev/null || true; \
      freeze-mtimes

# Oh-My-Zsh + 4 custom plugins, cloned straight into /out/home/toolbox — the
# final destination, so nothing downstream has to relocate it. It used to land
# in the node image's home and ride on the user-setup layer's `usermod -d -m`,
# which
# forced this COPY above the whole RUN tail and made OMZ_COMMIT — the most
# bumped ARG in the file — cost half the image per bump (ADR 0002).
#
# The permissions are set HERE for the same reason: the user-setup layer's
# `chmod -R a+rwX /home/toolbox` runs before this COPY lands and cannot cover
# it. Getting this wrong fails silently on a green build and only breaks for a
# host UID other than 1000 — smoke-test.sh asserts it.
#
# `.git` retained (per R-05, SPEC ZSH-02 acceptance: `git rev-parse HEAD`
# equals OMZ_COMMIT). Delta ~24 MB, within 50 MB budget. Every checkout it keeps
# — the OMZ tree and each plugin — goes through `freeze-git` before the chmod,
# which is what makes this stage's layer a function of the commits it pins.
#
# Pattern: `git init + remote add + fetch --depth=1 <sha> + checkout FETCH_HEAD`.
# `git clone --depth=1 --branch <sha>` FAILS — --branch accepts named refs only.
# The OMZ tree checks out as branch `master`, for `omz update`
# (docs/internals/image-build.md#updatable-checkouts).
# GitHub enables `uploadpack.allowReachableSHA1InWant=true`, so full-SHA fetches
# work. Abbreviated SHAs do NOT work — always use the full 40-char form.
FROM fetch-base AS fetch-omz
ARG OMZ_COMMIT
ARG ZSH_AUTOSUGGESTIONS_COMMIT
ARG ZSH_SYNTAX_HIGHLIGHTING_COMMIT
ARG ZSH_COMPLETIONS_COMMIT
ARG FZF_TAB_COMMIT
RUN set -eux; \
      git -c init.defaultBranch=master init /out/home/toolbox/.oh-my-zsh; \
      git -C /out/home/toolbox/.oh-my-zsh remote add origin https://github.com/ohmyzsh/ohmyzsh.git; \
      git -C /out/home/toolbox/.oh-my-zsh fetch --depth=1 origin "${OMZ_COMMIT}"; \
      git -C /out/home/toolbox/.oh-my-zsh checkout -B master FETCH_HEAD; \
      freeze-git /out/home/toolbox/.oh-my-zsh; \
      for triplet in \
        "zsh-autosuggestions|https://github.com/zsh-users/zsh-autosuggestions.git|${ZSH_AUTOSUGGESTIONS_COMMIT}" \
        "zsh-syntax-highlighting|https://github.com/zsh-users/zsh-syntax-highlighting.git|${ZSH_SYNTAX_HIGHLIGHTING_COMMIT}" \
        "zsh-completions|https://github.com/zsh-users/zsh-completions.git|${ZSH_COMPLETIONS_COMMIT}" \
        "fzf-tab|https://github.com/Aloxaf/fzf-tab.git|${FZF_TAB_COMMIT}" ; do \
        name=$(echo "$triplet" | cut -d'|' -f1); \
        url=$(echo "$triplet"  | cut -d'|' -f2); \
        sha=$(echo "$triplet"  | cut -d'|' -f3); \
        dir="/out/home/toolbox/.oh-my-zsh/custom/plugins/$name"; \
        git init "$dir"; \
        git -C "$dir" remote add origin "$url"; \
        git -C "$dir" fetch --depth=1 origin "$sha"; \
        git -C "$dir" checkout FETCH_HEAD; \
        freeze-git "$dir"; \
      done; \
      echo '# managed by toolbox — see /etc/zsh/zshrc' > /out/home/toolbox/.zshrc; \
      chmod -R a+rwX /out/home/toolbox; \
      freeze-mtimes

# Homebrew (Linuxbrew). Shallow tag clone at the DEFAULT prefix — bottles
# only work at /home/linuxbrew/.linuxbrew; the official installer is unusable
# in a RUN (refuses root, clones unpinned `main`). Layout mirrors what the
# installer produces: repo at …/Homebrew + bin/brew symlink (relative — valid
# after COPY). Pre-built _brew zsh completion ships from the clone (bat/fd/eza
# precedent). Variable host UID handling: world-writable prefix (same pattern
# as /home/toolbox); the system-level safe.directory for the root-owned clone
# is added in the final stage (~/.gitconfig may be a RO host mount — must not
# be edited). brew refuses to RUN as root → presence check only;
# smoke-test.sh runs `brew --version` as the runtime user.
# NO_ANALYTICS/NO_AUTO_UPDATE env set in the final stage next to the PATH ENV.
# The clone fetches branches with origin/HEAD set, for `brew update`
# (docs/internals/image-build.md#updatable-checkouts).
# The clone goes through `freeze-git` before the chmod: `brew --version` reads
# the checkout with `git describe`, so the repository has to stay a repository,
# and it is the pack this stage keeps that has to stop moving instead.
FROM fetch-base AS fetch-brew
ARG HOMEBREW_VERSION
RUN set -eux; \
      repo=/out/home/linuxbrew/.linuxbrew/Homebrew; \
      git clone --depth 1 --branch "${HOMEBREW_VERSION}" https://github.com/Homebrew/brew "$repo"; \
      git -C "$repo" config remote.origin.fetch '+refs/heads/*:refs/remotes/origin/*'; \
      git -C "$repo" symbolic-ref refs/remotes/origin/HEAD refs/remotes/origin/main; \
      freeze-git "$repo"; \
      mkdir -p /out/home/linuxbrew/.linuxbrew/bin; \
      ln -s ../Homebrew/bin/brew /out/home/linuxbrew/.linuxbrew/bin/brew; \
      cp "$repo/completions/zsh/_brew" \
        /out/usr/share/zsh/vendor-completions/_brew; \
      chmod -R a+rwX /out/home/linuxbrew; \
      test -x /out/home/linuxbrew/.linuxbrew/bin/brew; \
      freeze-mtimes

# ============================== Final stage ==================================

# CodeGraph (deterministic code-symbol graph: tree-sitter -> SQLite/FTS5, exposed
# as an MCP server + CLI) in its own stage, so a bump moves one `--link` layer
# instead of every tail RUN below it (ADR 0002, follow-up 2). The base must be the
# SAME node image as the final stage: an npm global tree is only valid on the
# runtime that resolved it, and the optional @colbymchenry/codegraph-<os>-<arch>
# dep is chosen by platform at install time. The npm meta-package is a thin shim
# and that platform package carries the bundled runtime + compiled library, so the
# weight prune stays scoped to the shim — never the package holding the binary.
#
# That platform package vendors its own Node next to the library, and the image
# already ships one from this very base image — two full Node runtimes for one
# major. The vendored copy is replaced by a symlink to the image's `node`, which
# is what the shim would have found anyway had it not been told to prefer the
# bundle. The major is asserted first and the build fails on a divergence, so an
# upstream bump past this base image's Node is a red build, never a silent swap
# onto an older runtime. The link is absolute: it resolves in-stage (same base
# image) and in the final image, which is what the re-run `--version` proves.
FROM node-base AS fetch-codegraph
SHELL ["/bin/bash", "-o", "pipefail", "-c"]
COPY --link --from=fetch-base /usr/local/bin/ /usr/local/bin/
ARG CODEGRAPH_VERSION
RUN --mount=type=cache,target=/root/.npm,id=npm-cache \
    set -eux; \
      mkdir -p /out/usr/local; \
      npm install -g --prefix /out/usr/local "@colbymchenry/codegraph@${CODEGRAPH_VERSION}"; \
      /out/usr/local/bin/codegraph --version; \
      prune-node-weight /out/usr/local/lib/node_modules/@colbymchenry/codegraph; \
      vendored_count=0; \
      for vendored in $(find /out/usr/local/lib/node_modules/@colbymchenry \
                          -type f -name node -perm -u+x); do \
        test "$("${vendored}" --version | cut -d. -f1)" = "$(node --version | cut -d. -f1)"; \
        ln -sf /usr/local/bin/node "${vendored}"; \
        vendored_count=$((vendored_count + 1)); \
      done; \
      test "${vendored_count}" -gt 0; \
      /out/usr/local/bin/codegraph --version; \
      # Optional-locks wrapper: export GIT_OPTIONAL_LOCKS=0 for codegraph only.
      # Rationale: docs/internals/image-build.md, codegraph optional-locks
      # wrapper. Two guards: the target must exist, and must not be the
      # wrapper path itself — a real shim there would have the wrapper exec
      # itself forever. \
      target="$(readlink -f /out/usr/local/bin/codegraph)"; \
      test -f "${target}"; \
      test "${target}" != /out/usr/local/bin/codegraph; \
      rm /out/usr/local/bin/codegraph; \
      printf '#!/bin/sh\n# Wrapper: background git status must not take index.lock (#1262).\nexec env GIT_OPTIONAL_LOCKS=0 "%s" "$@"\n' "${target#/out}" \
        > /out/usr/local/bin/codegraph; \
      chmod 0755 /out/usr/local/bin/codegraph; \
      freeze-mtimes

# pi coding agent (npm `@earendil-works/pi-coding-agent`, binary `pi`) in its
# own stage, for the reason fetch-codegraph states above and more sharply:
# upstream ships several releases a week, and anywhere in the tail that cadence
# re-runs every RUN below it AND raises the bounded cost of every tool above it
# (ADR 0002 — "Moving a tool out of the tail"). Here a bump moves one `--link`
# layer whatever its position, and the MAX_LAYERS=6 calibration is untouched.
# It builds on `node-base` for the reason that stage states: an npm global
# tree is only valid on the runtime that resolved it.
#
# The weight prune spares `docs/`, `examples/` and `README.md` at the package
# root: pi resolves all three off its own package dir at runtime
# (`getReadmePath()` / `getDocsPath()` / `getExamplesPath()`), prints
# `docs/providers.md` as a live pointer from the /login dialog, and reads them
# as its own documentation. Same trap as the playwright-cli skills. Matched by
# path rather than by name — unlike playwright's relocatable skill tree these
# three are pinned to the package root by construction, and a path match still
# prunes a nested `docs/` inside a bundled dep. The `test -s` lines pin the
# exact files those getters resolve, so an upstream relocation fails the build
# instead of shipping an agent whose own docs are gone.
#
# Runtime knobs live in the "pi env knobs" ENV block in the final stage, not
# here: a fetch stage contributes through `COPY --from` alone, which carries
# filesystem and not image metadata, so an ENV set here would vanish silently.
FROM node-base AS fetch-pi
SHELL ["/bin/bash", "-o", "pipefail", "-c"]
COPY --link --from=fetch-base /usr/local/bin/freeze-mtimes /usr/local/bin/freeze-mtimes
ARG PI_CLI_VERSION
RUN --mount=type=cache,target=/root/.npm,id=npm-cache \
    set -eux; \
      mkdir -p /out/usr/local; \
      npm install -g --prefix /out/usr/local "@earendil-works/pi-coding-agent@${PI_CLI_VERSION}"; \
      /out/usr/local/bin/pi --version; \
      pkg=/out/usr/local/lib/node_modules/@earendil-works/pi-coding-agent; \
      find "$pkg" \
        \( -path "$pkg/docs" -o -path "$pkg/examples" -o -path "$pkg/README.md" \) -prune -o \
        \( -type f \( -name '*.map' -o -name '*.md' -o -name '*.markdown' -o -name 'CHANGELOG*' -o -name 'AUTHORS*' \) \
        -o -type d \( -name docs -o -name examples -o -name example -o -name __tests__ -o -name .github \) \) \
        -prune -exec rm -rf {} +; \
      test -s "$pkg/README.md"; \
      test -s "$pkg/docs/providers.md"; \
      test -n "$(ls -A "$pkg/examples")"; \
      # /usr/local/bin/pi is the bin/pi wrapper, COPYed in the final stage: an
      # asset rather than a printf here like the claude/codegraph shims, since
      # it carries a subcommand list. It execs this exact path, so an upstream
      # move fails here. \
      test "$(readlink -f /out/usr/local/bin/pi)" = "$pkg/dist/bundle/cli.js"; \
      rm /out/usr/local/bin/pi; \
      freeze-mtimes

# OCI CLI. No upstream binary release, so it stays a pip install — but into its
# own venv at /opt/oci-cli rather than the system site-packages, for two reasons.
# A bump now moves one `--link` layer instead of every tail RUN below it (ADR
# 0002, follow-up 2); and it ends the shared-site-packages coupling with
# graphifyy, where whichever pip ran last silently decided the version of every
# dependency the two share, with only graphify's build-time import check to
# notice — and that check ran before oci was installed. The venv is created at
# its final path so the console-script shebangs already read /opt/oci-cli/bin,
# which is where the copy lands it. `python3` inside the venv is a symlink to the
# system interpreter: trixie here and trixie in the final stage, so the same
# minor on both sides — move this FROM with `node-base`'s Debian suite. PEP 668
# no longer applies, so --break-system-packages is gone with it.
FROM debian:trixie-slim AS fetch-oci
SHELL ["/bin/bash", "-o", "pipefail", "-c"]
COPY --link --from=fetch-base /usr/local/bin/ /usr/local/bin/
ARG DEBIAN_FRONTEND=noninteractive
ARG OCI_VERSION
RUN --mount=type=cache,target=/var/cache/apt,sharing=locked,id=fetch-apt-cache \
    --mount=type=cache,target=/var/lib/apt/lists,sharing=locked,id=fetch-apt-lists \
    --mount=type=cache,target=/root/.cache/pip,id=pip-cache \
    set -eux; \
      rm -f /etc/apt/apt.conf.d/docker-clean; \
      apt-get update -qqy; \
      apt-get install -qqy --no-install-recommends python3 python3-venv; \
      python3 -m venv /opt/oci-cli; \
      /opt/oci-cli/bin/pip install --timeout 300 --retries 5 "oci-cli==${OCI_VERSION}"; \
      /opt/oci-cli/bin/oci --version; \
      # The installer is not the installed thing: nothing in the image re-resolves
      # this venv, so pip and its build-time company are dead weight the moment the
      # install returns. `oci` imports neither (checked: no pkg_resources import in
      # oci_cli, oci or services), and the two commands below prove the venv still
      # runs without them — a plain `--version` would not, it never reaches a
      # subcommand tree.
      SP=$(/opt/oci-cli/bin/python -c 'import sysconfig; print(sysconfig.get_paths()["purelib"])'); \
      test -d "${SP}/pip"; \
      rm -rf "${SP}"/pip "${SP}"/pip-*.dist-info \
             "${SP}"/setuptools "${SP}"/setuptools-*.dist-info \
             "${SP}"/pkg_resources "${SP}"/_distutils_hack \
             "${SP}"/distutils-precedence.pth \
             /opt/oci-cli/bin/pip /opt/oci-cli/bin/pip3 /opt/oci-cli/bin/pip3.*; \
      /opt/oci-cli/bin/oci --help >/dev/null; \
      /opt/oci-cli/bin/oci os ns get --help >/dev/null; \
      # Below every `oci` above, never between them: why, and the test that holds
      # it, are in .claude/rules/image-build.md ("Delete only from the layer that
      # created the bytes").
      find /opt/oci-cli -type d -name __pycache__ -prune -exec rm -rf {} + 2>/dev/null || true; \
      mkdir -p /out/opt /out/usr/local/bin; \
      cp -a /opt/oci-cli /out/opt/oci-cli; \
      ln -s /opt/oci-cli/bin/oci /out/usr/local/bin/oci; \
      freeze-mtimes

# pre-commit (git hook framework; how repos opt in: README). A venv at its final
# path, as fetch-oci, so the hook `pre-commit install` writes records
# /opt/pre-commit/bin/python3, a path every image rebuild keeps. Same Debian-suite
# coupling as fetch-oci (its venv python3 is the system one): move this FROM with
# `node-base`'s suite. pip stays in the venv: the cut fetch-oci makes was proven
# safe for oci alone.
FROM debian:trixie-slim AS fetch-pre-commit
SHELL ["/bin/bash", "-o", "pipefail", "-c"]
COPY --link --from=fetch-base /usr/local/bin/ /usr/local/bin/
ARG DEBIAN_FRONTEND=noninteractive
ARG PRE_COMMIT_VERSION
RUN --mount=type=cache,target=/var/cache/apt,sharing=locked,id=fetch-apt-cache \
    --mount=type=cache,target=/var/lib/apt/lists,sharing=locked,id=fetch-apt-lists \
    --mount=type=cache,target=/root/.cache/pip,id=pip-cache \
    set -eux; \
      rm -f /etc/apt/apt.conf.d/docker-clean; \
      apt-get update -qqy; \
      apt-get install -qqy --no-install-recommends python3 python3-venv; \
      python3 -m venv /opt/pre-commit; \
      /opt/pre-commit/bin/pip install --timeout 300 --retries 5 "pre-commit==${PRE_COMMIT_VERSION}"; \
      /opt/pre-commit/bin/pre-commit --version; \
      # Below every pre-commit above: .claude/rules/image-build.md ("Delete only
      # from the layer that created the bytes").
      find /opt/pre-commit -type d -name __pycache__ -prune -exec rm -rf {} + 2>/dev/null || true; \
      mkdir -p /out/opt /out/usr/local/bin; \
      cp -a /opt/pre-commit /out/opt/pre-commit; \
      ln -s /opt/pre-commit/bin/pre-commit /out/usr/local/bin/pre-commit; \
      freeze-mtimes

# The three heaviest tail RUNs, moved out — ADR 0002 follow-up 2, which named
# the direction and left it undone: "with the tail emptied, an archive update
# moves the base layer and little else". Emptying the tail is not about total
# size at all. A tail RUN is parent-chained below the unpinned apt layer, so an
# Archive Drift moves it whole, every time, for nothing anyone edited; a
# `COPY --link` from a fetch stage moves only when its own `/out` bytes change.
# These three carried 857 MB of that chain between them. Everything below is
# the pattern fetch-codegraph already established: same node base image as the
# final stage (an npm global tree is only valid on the runtime that resolved
# it), `--prefix /out/usr/local`, the verification run through `/out`, the
# weight prune scoped to the installed tree, `freeze-mtimes` last.
#
# What did NOT move, and why: `playwright`. Its tail RUN calls
# `playwright install-deps chromium`, whose package set is computed from the
# installed playwright version — over a hundred on a bare Debian slim, and a bump
# can change it. Freezing that list into the base apt layer without a guard
# fails the way this repo has been burned before: exit 0, a browser that will
# not start. It needs the list extracted in-stage and asserted against the apt
# layer by a test, and that is its own change. → CONTEXT.md "Archive Drift"

# Azure CLI. Self-contained under /opt/az (own interpreter), so the stage copies
# that tree plus the three files the deb puts outside it. Telemetry is off here
# for the build, not for the user: its subprocess races the __pycache__ cleanup
# on qemu arm64. The runtime knob of the same name lives below the tail.
# Microsoft publishes no azure-cli suite for this stage's Debian release, so it
# installs the previous release's build: every Depends of that deb resolves here
# (`libssl3` through `libssl3t64`'s Provides), and `/opt/az` carries its own
# interpreter. Switch both `bookworm` literals when a matching suite appears.
# → ADR 0019
FROM fetch-base AS fetch-azure
SHELL ["/bin/bash", "-o", "pipefail", "-c"]
ARG DEBIAN_FRONTEND=noninteractive
ARG TARGETARCH
ARG AZURE_CLI_VERSION
ENV AZURE_CORE_COLLECT_TELEMETRY=false
RUN --mount=type=cache,target=/var/cache/apt,sharing=locked,id=fetch-apt-cache-azure \
    --mount=type=cache,target=/var/lib/apt/lists,sharing=locked,id=fetch-apt-lists-azure \
    set -eux; \
      apt-get update -qqy; \
      apt-get install -qqy --no-install-recommends gnupg; \
      install -d -m 0755 /etc/apt/keyrings; \
      curl -fsSL --retry 10 --retry-delay 5 --retry-all-errors --retry-max-time 120 https://packages.microsoft.com/keys/microsoft.asc \
        | gpg --dearmor -o /etc/apt/keyrings/microsoft.gpg; \
      echo "deb [arch=${TARGETARCH} signed-by=/etc/apt/keyrings/microsoft.gpg] https://packages.microsoft.com/repos/azure-cli/ bookworm main" \
        > /etc/apt/sources.list.d/azure-cli.list; \
      apt-get update -qqy; \
      apt-get install -qqy --no-install-recommends "azure-cli=${AZURE_CLI_VERSION}-1~bookworm"; \
      az --version; \
      # Strip headless-useless stdlib (IDE, turtle, GUI, pydoc).
      for d in idlelib turtledemo tkinter pydoc_data; do \
        rm -rf /opt/az/lib/python*/$d; \
      done; \
      # And the toolchain for building C extensions against az's bundled Python:
      # headers, the static libpython (shipped twice, once under lib/ and once
      # under the config dir) and the Makefile/config tree they go with. Nothing
      # in this image compiles against that interpreter. `az extension add` is
      # unaffected — it installs wheels through az's own pip, which stays.
      rm -rf /opt/az/include \
             /opt/az/lib/libpython*.a \
             /opt/az/lib/python*/config-*; \
      az version >/dev/null; \
      az storage blob --help >/dev/null; \
      # Below every `az` above, never between them: why, and the test that holds
      # it, are in .claude/rules/image-build.md ("Delete only from the layer that
      # created the bytes").
      find /opt/az -type d -name __pycache__ -prune -exec rm -rf {} + 2>/dev/null || true; \
      mkdir -p /out/opt /out/usr/bin /out/etc/bash_completion.d; \
      cp -a /opt/az /out/opt/az; \
      cp -a /usr/bin/az /out/usr/bin/az; \
      cp -a /etc/bash_completion.d/azure-cli /out/etc/bash_completion.d/azure-cli; \
      freeze-mtimes

# Codex system config (/etc/codex/config.toml), an Image Default: the image's
# agent instructions as `developer_instructions`, generated from the one source
# file. Inline text is the only form that adds to the base prompt
# (`model_instructions_file` replaces it). A TOML literal string cannot hold
# three single quotes, so the build fails on them instead of shipping a config
# Codex rejects.
#
# Also the image's Codex hooks (/etc/codex/hooks.json), an Image Default too:
# Codex runs a system-layer hook as managed, with no per-user trust step, where
# a hook in ~/.codex/hooks.json is skipped until the developer trusts it by hand
# (codex-rs/hooks/src/engine/discovery.rs, hook_trust_status). Worktrunk's
# markers come from bin/worktrunk-markers-lib.sh, the source Claude Code's are
# built from too; Herdr and Atuin add theirs with their own installers, so a
# version bump carries its hook. The installers also write
# trust entries and a feature flag into config.toml: managed hooks need
# neither, so that file stays behind in the scratch CODEX_HOME.
FROM fetch-base AS gen-codex-config
SHELL ["/bin/bash", "-o", "pipefail", "-c"]
COPY --link --from=fetch-jq    /out/ /
COPY --link --from=fetch-atuin /out/ /
COPY --link --from=fetch-herdr /out/ /
COPY --link agent-instructions.md /tmp/agent-instructions.md
COPY --link bin/agent-topology-lib.sh bin/worktrunk-markers-lib.sh bin/codex-hooks-check.sh /tmp/lib/
RUN set -eux; \
      if grep -qF "'''" /tmp/agent-instructions.md; then exit 1; fi; \
      mkdir -p /out/etc/codex; \
      { printf "developer_instructions = '''\n"; cat /tmp/agent-instructions.md; printf "'''\n"; } \
        > /out/etc/codex/config.toml; \
      mkdir -p /etc/codex /tmp/home; \
      . /tmp/lib/agent-topology-lib.sh; \
      . /tmp/lib/worktrunk-markers-lib.sh; \
      _wt_merge_hooks /etc/codex/hooks.json "$(_wt_marker_groups /usr/local/bin/wt "$_wt_codex_events")"; \
      toolbox_merge_guardrails /etc/codex/hooks.json; \
      HOME=/tmp/home CODEX_HOME=/etc/codex herdr integration install codex; \
      HOME=/tmp/home CODEX_HOME=/etc/codex atuin setup --only --agent-history --agents codex; \
      bash /tmp/lib/codex-hooks-check.sh /etc/codex/hooks.json; \
      install -m 0644 /etc/codex/hooks.json /out/etc/codex/hooks.json; \
      install -m 0755 /etc/codex/herdr-agent-state.sh /out/etc/codex/herdr-agent-state.sh; \
      freeze-mtimes

# OpenAI Codex CLI. `bubblewrap`, which its in-tool sandbox needs, is a dpkg
# install and cannot ride a COPY — it lives in the base apt layer instead.
FROM node-base AS fetch-codex
SHELL ["/bin/bash", "-o", "pipefail", "-c"]
COPY --link --from=fetch-base /usr/local/bin/ /usr/local/bin/
ARG CODEX_CLI_VERSION
RUN --mount=type=cache,target=/root/.npm,id=npm-cache \
    set -eux; \
      mkdir -p /out/usr/local /out/usr/share/zsh/vendor-completions; \
      npm install -g --prefix /out/usr/local "@openai/codex@${CODEX_CLI_VERSION}"; \
      /out/usr/local/bin/codex --version; \
      /out/usr/local/bin/codex completion zsh > /out/usr/share/zsh/vendor-completions/_codex; \
      prune-node-weight /out/usr/local/lib/node_modules/@openai; \
      freeze-mtimes

# Playwright. Only the npm package: the browser is fetched on demand at runtime
# into the ~/.toolbox/playwright-cache bind (init.d/40-playwright-cli.sh), and
# Chromium's apt deps are in the base apt layer — see the note there for why
# they cannot ride this COPY and what guards the list. Firefox/WebKit deps are
# still skipped; opt in at runtime.
FROM node-base AS fetch-playwright
SHELL ["/bin/bash", "-o", "pipefail", "-c"]
COPY --link --from=fetch-base /usr/local/bin/ /usr/local/bin/
ARG PLAYWRIGHT_VERSION
RUN --mount=type=cache,target=/root/.npm,id=npm-cache \
    set -eux; \
      mkdir -p /out/usr/local; \
      npm install -g --prefix /out/usr/local "playwright@${PLAYWRIGHT_VERSION}"; \
      /out/usr/local/bin/playwright --version; \
      prune-node-weight /out/usr/local/lib/node_modules/playwright; \
      freeze-mtimes

# Cloudflare Wrangler (primary Workers CLI). State under ~/.config/.wrangler/
# via xdg-app-paths(".wrangler"). OAuth callback is static localhost:8976 —
# use `toolbox shell -B -p 8976:8976`. The metrics knob lives below the tail.
FROM node-base AS fetch-wrangler
SHELL ["/bin/bash", "-o", "pipefail", "-c"]
COPY --link --from=fetch-base /usr/local/bin/ /usr/local/bin/
ARG WRANGLER_VERSION
RUN --mount=type=cache,target=/root/.npm,id=npm-cache \
    set -eux; \
      mkdir -p /out/usr/local; \
      npm install -g --prefix /out/usr/local "wrangler@${WRANGLER_VERSION}"; \
      /out/usr/local/bin/wrangler --version; \
      prune-node-weight /out/usr/local/lib/node_modules/wrangler; \
      freeze-mtimes

# The rest of the tail, moved out — the second pass at ADR 0002's follow-up 2,
# and the one that finishes it. The reasons are the four above's: a tail RUN is
# parent-chained below the deliberately-unpinned apt layer, so an Archive Drift
# moves it whole every time for nothing anyone edited, and a bump near the top
# of the tail rebuilds everything under it. After these six the tail holds no
# version install but pnpm, which corepack materialises into its own cache
# rather than into a prefix a COPY could carry.
#
# Same pattern as the four: the node base image the final stage uses (an npm
# global tree is only valid on the runtime that resolved it),
# `--prefix /out/usr/local`, the verification run through `/out`, the weight
# prune scoped to the installed tree, `freeze-mtimes` last.

# TypeScript language server (TS/JS LSP for Claude Code typescript-lsp plugin)
# plus the global `tsc`. The server drives tsserver.js: it takes the
# workspace's own typescript when present, else `require.resolve('typescript')`
# from its own bundle. The global typescript is the native (Go) major, which
# ships no tsserver.js, so a JS-major typescript is nested in the server's own
# node_modules, where that resolve finds it before the global one. Installed
# via a scratch prefix: `npm install` inside the server's package dir would
# pull its whole devDependencies tree. The resolve check mirrors the server's
# fallback and fails the build if either side moves.
# `@vue/typescript-plugin` is nested beside that typescript for the same
# reason: a tsserver probes for tsconfig `compilerOptions.plugins` only next to
# its own install, so the nested one never sees a project's node_modules. The
# language server finds a workspace typescript only at or above the workspace
# root, so a Vue app in a subfolder of the repo lands on the nested tsserver.
# Inert until a project names the plugin in its tsconfig.
FROM node-base AS fetch-typescript
SHELL ["/bin/bash", "-o", "pipefail", "-c"]
COPY --link --from=fetch-base /usr/local/bin/ /usr/local/bin/
ARG TYPESCRIPT_VERSION
ARG TYPESCRIPT_LANGUAGE_SERVER_VERSION
ARG TYPESCRIPT_TSSERVER_VERSION
ARG VUE_TYPESCRIPT_PLUGIN_VERSION
RUN --mount=type=cache,target=/root/.npm,id=npm-cache \
    set -eux; \
      mkdir -p /out/usr/local; \
      npm install -g --prefix /out/usr/local "typescript@${TYPESCRIPT_VERSION}" \
        "typescript-language-server@${TYPESCRIPT_LANGUAGE_SERVER_VERSION}"; \
      tls=/out/usr/local/lib/node_modules/typescript-language-server; \
      npm install -g --prefix /tmp/tsserver "typescript@${TYPESCRIPT_TSSERVER_VERSION}"; \
      mkdir -p "${tls}/node_modules"; \
      mv /tmp/tsserver/lib/node_modules/typescript "${tls}/node_modules/typescript"; \
      rm -rf /tmp/tsserver; \
      npm install -g --prefix /tmp/vueplugin "@vue/typescript-plugin@${VUE_TYPESCRIPT_PLUGIN_VERSION}"; \
      mkdir -p "${tls}/node_modules/@vue"; \
      mv /tmp/vueplugin/lib/node_modules/@vue/typescript-plugin "${tls}/node_modules/@vue/typescript-plugin"; \
      rm -rf /tmp/vueplugin; \
      node -e "const p=require('path'),r=require('module').createRequire(p.join(process.argv[1],'lib/cli.mjs')); require('fs').accessSync(p.join(p.dirname(r.resolve('typescript')),'tsserver.js'))" "${tls}"; \
      node -e "require('module').createRequire(require('path').join(process.argv[1],'node_modules/typescript/lib/tsserver.js')).resolve('@vue/typescript-plugin')" "${tls}"; \
      /out/usr/local/bin/tsc --version; \
      /out/usr/local/bin/typescript-language-server --version; \
      prune-node-weight /out/usr/local/lib/node_modules/typescript "${tls}"; \
      freeze-mtimes

# Pyright language server (Python LSP for Claude Code plugin).
FROM node-base AS fetch-pyright
SHELL ["/bin/bash", "-o", "pipefail", "-c"]
COPY --link --from=fetch-base /usr/local/bin/ /usr/local/bin/
ARG PYRIGHT_VERSION
RUN --mount=type=cache,target=/root/.npm,id=npm-cache \
    set -eux; \
      mkdir -p /out/usr/local; \
      npm install -g --prefix /out/usr/local "pyright@${PYRIGHT_VERSION}"; \
      /out/usr/local/bin/pyright --version; \
      prune-node-weight /out/usr/local/lib/node_modules/pyright; \
      freeze-mtimes

# Cloudflare `cf` (Wrangler vNext preview). Its state splits across two upstream
# paths (credential store + user config), both bound under ~/.toolbox/cf/ — the
# canonical targets live in the cf-auth/cf-config entries of
# internal/mountplan/defaults.go, not restated here (they move upstream).
# No _cf completion: upstream withdrew the `completions <shell>` subcommand and
# does not register the yargs default `completion` either. Reinstate it here
# when it comes back; a broken generator fails the build, which is how its
# removal was noticed in the first place.
#
# No dist patch either: cf binds 127.0.0.1 on a port from its callback range
# (startPort 8877, maxPortAttempts 10) and advertises a `localhost`
# redirect_uri — same shape as sonar. The OAuth callback is delivered by the
# loopback bridge (`--oauth cf` = `-B -p 8877-8886:8877-8886`; see
# internal/sessionplan/oauth.go and docs/commands.md#loopback-bridge), so no
# host-literal rewrite is needed. There used to be a `localhost`→`0.0.0.0` sed
# here; it had to be retargeted on every release as minified variable names
# drifted (#403), and once upstream started sending the advertised host as the
# redirect_uri it poisoned that too — Cloudflare rejected the `0.0.0.0`
# callback as an unregistered redirect url. Dropped for good.
FROM node-base AS fetch-cf
SHELL ["/bin/bash", "-o", "pipefail", "-c"]
COPY --link --from=fetch-base /usr/local/bin/ /usr/local/bin/
ARG CF_CLI_VERSION
RUN --mount=type=cache,target=/root/.npm,id=npm-cache \
    set -eux; \
      mkdir -p /out/usr/local; \
      npm install -g --prefix /out/usr/local "cf@${CF_CLI_VERSION}"; \
      /out/usr/local/bin/cf --version; \
      prune-node-weight /out/usr/local/lib/node_modules/cf; \
      freeze-mtimes

# playwright-cli (agent companion). Binary name has `-cli` suffix. The skill is
# installed per-repo on opt-in (`pwcli-init`, refreshed by `toolbox-refresh`) by
# copying the templates bundled in the package. Those template trees are
# .md-only, so `prune-node-weight` has to spare them — it does, by directory
# name, for every stage; without that the prune empties the skill source and
# `playwright-cli install --skills` produces an empty skill.
#
# The `test -s` below is this stage's own half of that guard, and it is what
# the name-based exclusion cannot cover: `@playwright/cli` pins its own version
# but pulls `playwright-core` on a floating range, and an upstream relocation
# of those trees once turned a path-based exclusion into a silent no-op. The
# path here is the exact file `cli-client/program.js` resolves via
# `libPath("tools", "skills", "playwright-cli", "SKILL.md")`, so the next move
# fails the build loudly instead of shipping an empty skill.
FROM node-base AS fetch-playwright-cli
SHELL ["/bin/bash", "-o", "pipefail", "-c"]
COPY --link --from=fetch-base /usr/local/bin/ /usr/local/bin/
ARG PLAYWRIGHT_CLI_VERSION
RUN --mount=type=cache,target=/root/.npm,id=npm-cache \
    set -eux; \
      mkdir -p /out/usr/local; \
      npm install -g --prefix /out/usr/local "@playwright/cli@${PLAYWRIGHT_CLI_VERSION}"; \
      /out/usr/local/bin/playwright-cli --version; \
      prune-node-weight /out/usr/local/lib/node_modules/@playwright; \
      test -s /out/usr/local/lib/node_modules/@playwright/cli/node_modules/playwright-core/lib/tools/skills/playwright-cli/SKILL.md; \
      freeze-mtimes

# Claude Code CLI. The runtime env knobs stay below the tail in the final stage
# (the "Claude Code env knobs" ENV block): none of them affects this install,
# and that is now literally true rather than a cache argument — the install has
# left the stage they sat in.
FROM node-base AS fetch-claude-code
SHELL ["/bin/bash", "-o", "pipefail", "-c"]
COPY --link --from=fetch-base /usr/local/bin/ /usr/local/bin/
ARG CLAUDE_CODE_VERSION
RUN --mount=type=cache,target=/root/.npm,id=npm-cache \
    set -eux; \
      mkdir -p /out/usr/local; \
      npm install -g --prefix /out/usr/local "@anthropic-ai/claude-code@${CLAUDE_CODE_VERSION}"; \
      /out/usr/local/bin/claude --version; \
      prune-node-weight /out/usr/local/lib/node_modules/@anthropic-ai; \
      # /usr/local/bin/claude is the bin/claude wrapper, COPYed in the final
      # stage. It execs this exact path, so an upstream move fails here. \
      test "$(readlink -f /out/usr/local/bin/claude)" = /out/usr/local/lib/node_modules/@anthropic-ai/claude-code/bin/claude.exe; \
      rm /out/usr/local/bin/claude; \
      freeze-mtimes

# graphify (knowledge-graph builder, Claude Code skill). PyPI name is
# `graphifyy` (double y); binary stays `graphify`. The `[sql]` extra pulls the
# SQL tree-sitter grammar so `.sql` files land in the graph; `tree-sitter-sql`
# ships manylinux wheels (x86_64 + aarch64) so it needs no build.
# `tree-sitter-dm` (transitive dep) ships only a win_amd64 wheel on PyPI, so
# pip builds it from sdist on Linux — gcc + python3-dev are installed here and
# never purged, because nothing outside /out leaves this stage.
#
# `pip --root /out` rather than a venv: it reproduces the exact layout the tail
# RUN produced (`/usr/local/lib/python3.*/dist-packages` + `/usr/local/bin`,
# console-script shebangs already reading `/usr/bin/python3`), so the system pip
# in the final image still resolves `pip show graphifyy` — which is what the
# smoke test asks. The coupling that made oci pick a venv is gone with oci: this
# is now the only thing in those dist-packages.
#
# That layout is a **version-derived path** (`dist-packages` under the
# interpreter's own minor), so the stage has to agree with the final image on
# which python3 that is — install against 3.x here and read it back on 3.y
# there and the tree is simply never on `sys.path`. Rather than assert it, the
# stage is FROM the **same image as the final stage** and installs python3 from
# the same Debian release, which is the `fetch-codegraph` rule (an npm global
# tree is only valid on the runtime that resolved it) applied to pip.
FROM node-base AS fetch-graphify
SHELL ["/bin/bash", "-o", "pipefail", "-c"]
COPY --link --from=fetch-base /usr/local/bin/ /usr/local/bin/
ARG DEBIAN_FRONTEND=noninteractive
ARG GRAPHIFY_VERSION
RUN --mount=type=cache,target=/var/cache/apt,sharing=locked,id=fetch-apt-cache \
    --mount=type=cache,target=/var/lib/apt/lists,sharing=locked,id=fetch-apt-lists \
    --mount=type=cache,target=/root/.cache/pip,id=pip-cache \
    set -eux; \
      rm -f /etc/apt/apt.conf.d/docker-clean; \
      apt-get update -qqy; \
      apt-get install -qqy --no-install-recommends \
        python3 python3-pip gcc python3-dev; \
      pip install --break-system-packages --root /out \
        --timeout 300 --retries 5 \
        "graphifyy[sql]==${GRAPHIFY_VERSION}"; \
      # The glob is the only way to name the interpreter's own minor here, so \
      # it is expanded where a second match can be caught: `echo` would have \
      # joined two of them into one path that exists nowhere, and the three \
      # checks below would then fail for a reason that has nothing to do with \
      # the install. \
      set -- /out/usr/local/lib/python3.*/dist-packages; \
      test "$#" -eq 1; \
      test -d "$1"; \
      PYTHONPATH="$1"; \
      export PYTHONPATH; \
      # No `--version` subcommand; `--help` is the smoke check. \
      python3 /out/usr/local/bin/graphify --help >/dev/null; \
      # Fail-fast that the [sql] extra resolved (grammar importable). \
      python3 -c "import tree_sitter_sql"; \
      python3 -c "import importlib.metadata as m; print(m.version('graphifyy'))"; \
      # Below every python3 above, never between them: why, and the test that \
      # holds it, are in .claude/rules/image-build.md ("Delete only from the \
      # layer that created the bytes"). \
      find /out/usr/local/lib/python* -type d -name __pycache__ -prune -exec rm -rf {} + 2>/dev/null || true; \
      freeze-mtimes

FROM node-base
# Pipes in RUN fail the build when any segment fails (hadolint DL4006).
SHELL ["/bin/bash", "-o", "pipefail", "-c"]

ARG TARGETARCH
ARG DEBIAN_FRONTEND=noninteractive
# Any version pin a final-stage RUN consumes is declared immediately above that
# single RUN, NEVER as a block here. An ARG in scope lands in the cache key of
# every RUN below it (the `|N` prefix in `docker history`), so one block at the
# top of the stage put all 14 in all 21 tail layers and any single tool bump
# rebuilt the whole tail. Scoping them is what made the cost positional, and
# therefore what made moving the tail out worth doing; the rule outlives the
# tail it was written for, because it binds whatever lands back in this stage.
# Held by `TestFinalStageARGsScopedToTheirRUN`. Cost figures, and what they can
# honestly be attributed to, are in ADR 0002's follow-up.

# consoledonottrack.com convention — honored by bun, playwright, and much of
# the JS toolchain users run in here (next, astro, turbo, …). claude is the
# one exemption: it reads DO_NOT_TRACK like DISABLE_TELEMETRY, which also
# turns off feature-flag fetching (flag-gated features, Remote Control
# auto-connect — see the Claude Code env knobs block). The exemption is the
# `env -u` in the bin/claude wrapper around the real binary.
ENV DO_NOT_TRACK=1

# Base apt deps. `rm -f docker-clean` keeps BuildKit cache mount populated.
#
# This layer is the one thing an Archive Drift always moves (its `apt-get
# install` is deliberately unpinned, and `TestFinalStageFirstRUNHasNoVersionARG`
# holds it first), so it is also the cheapest place to put an apt package a
# fetch stage cannot install for itself: a `COPY --link` carries files, not
# dpkg state. `bubblewrap` is here for that reason — `fetch-codex` builds the
# CLI but codex's in-tool sandbox needs the binary in the final rootfs, and
# adding it to a layer that is rebuilt on every drift anyway costs nothing.
# `python3-venv` likewise: Debian keeps `ensurepip` out of `python3`, so
# without it `python3 -m venv` and `python3 -m ensurepip` fail in the shell.
# Anything moved here must be a package whose set is *static*; a dynamic,
# version-derived dependency set (playwright's, notably) needs a guard before
# it can follow. → ADR 0002 follow-up 2, CONTEXT.md "Archive Drift"
RUN --mount=type=cache,target=/var/cache/apt,sharing=locked,id=apt-cache \
    --mount=type=cache,target=/var/lib/apt/lists,sharing=locked,id=apt-lists \
    set -eux; \
    rm -f /etc/apt/apt.conf.d/docker-clean; \
    apt-get update -qqy; \
    apt-get install -qqy --no-install-recommends \
      bind9-dnsutils \
      bubblewrap \
      ca-certificates \
      curl \
      file \
      gettext-base \
      git \
      gnupg \
      inetutils-telnet \
      less \
      libnss3-tools \
      libpython3.13-minimal \
      libpython3.13-stdlib \
      make \
      ncurses-bin \
      openssh-client \
      procps \
      python-is-python3 \
      python3 \
      python3-pip \
      python3-venv \
      ripgrep \
      socat \
      sudo \
      tmux \
      tree \
      tzdata \
      unzip \
      vim-tiny \
      wget; \
    # Chromium's runtime dependencies, which `playwright install-deps chromium`
    # used to install from a tail RUN. They are here rather than in
    # fetch-playwright because a `COPY --link` carries files, not dpkg state,
    # and here they ride a layer an Archive Drift rebuilds anyway.
    #
    # These are the packages playwright asks for, NOT what apt resolves them to
    # — the transitives are apt's job and pinning them would break on a Debian
    # rename. Derived by asking playwright on a bare trixie
    # (`playwright install-deps --dry-run chromium`) and subtracting everything
    # that is a dependency of something else in the set. Verified identical on
    # amd64 and arm64.
    #
    # Minus `xvfb`, on purpose: it only serves a *headed* browser, and its
    # mesa/LLVM chain is dead weight Chromium never uses (it renders WebGL through
    # its own SwiftShader). Headless is the only mode supported here. Dropping
    # it un-subtracts `libxfixes3` and `libxrandr2`, which Chromium links and
    # which reached the image only through that chain — hence listed below.
    # → docs/adr/0016-image-size-two-denominators.md, "Amendment: xvfb dropped"
    #
    # The set is version-derived, so it can move under a Renovate bump with no
    # edit here, and a missing lib shows up as a browser that will not start —
    # exit 0, green build. What catches that is `playwright deps` in
    # smoke-test.sh, which runs `install-deps --dry-run chromium` against the
    # finished image and fails unless playwright itself reports the set
    # complete (`xvfb` the one tolerated absence). **Do not edit this list
    # without re-deriving it**, and do not drop that check.
    apt-get install -qqy --no-install-recommends \
      fonts-freefont-ttf \
      fonts-ipafont-gothic \
      fonts-liberation \
      fonts-noto-color-emoji \
      fonts-tlwg-loma-otf \
      fonts-unifont \
      fonts-wqy-zenhei \
      libasound2t64 \
      libatk-bridge2.0-0t64 \
      libcairo2 \
      libcups2t64 \
      libgbm1 \
      libnss3 \
      libpango-1.0-0 \
      libxcomposite1 \
      libxdamage1 \
      libxfixes3 \
      libxkbcommon0 \
      libxrandr2 \
      xfonts-scalable; \
    # vim-tiny is sourced as /etc/vim/vimrc.tiny when invoked as `vi`, and that
    # file sets `compatible` — which leaves arrow keys unmapped in insert mode
    # (they emit literal A/B/C/D) and backspace unable to delete past the insert
    # point. Override both so `vi`/`kubectl edit` are usable. Last `set` wins.
    printf '\nset nocompatible\nset backspace=indent,eol,start\n' >> /etc/vim/vimrc.tiny

# Runtime knobs for the fetched tools above.
#   CHECKPOINT_DISABLE: opt out of HashiCorp Checkpoint pings (tofu,
#     inherited from Terraform).
#   GOOGLE_WORKSPACE_CLI_KEYRING_BACKEND=file: gws writes auth key to
#     ~/.config/gws/.encryption_key (no D-Bus inside container).
#   ATUIN_CONFIG_DIR consolidates config + DB under one bind-mount.
#   CLOUDSDK_CORE_DISABLE_USAGE_REPORTING: opt out of gcloud usage telemetry.
#   CLOUDSDK_COMPONENT_MANAGER_DISABLE_UPDATE_CHECK: suppress the
#     "Updates are available" nag on every gcloud call. Component upgrades
#     inside the container wouldn't persist past `toolbox stop` anyway — the
#     canonical upgrade path is bumping GCLOUD_VERSION (Renovate-managed).
#   CLOUDSDK_SURVEY_PROMPT_DISABLE: suppress the survey nag printed at the
#     tail of authenticated commands.
#   SONARQUBE_CLI_KEYCHAIN_FILE: sonar stores tokens via Bun.secrets →
#     libsecret, which fails fatally without a D-Bus secret service; the
#     file backend (src/lib/keychain.ts) lands the token (plaintext JSON)
#     inside the ~/.sonar bind-mount so `sonar auth login` survives
#     `toolbox stop`.
#   HERDR_SOCKET_PATH / HERDR_CLIENT_SOCKET_PATH: herdr derives its unix
#     socket paths from config_dir (~/.config/herdr) and ignores
#     XDG_RUNTIME_DIR. That dir is a Docker-Desktop bind mount (fakeowner
#     fs), which rejects chmod() on non-regular files — the server binds the
#     socket fine, then fatally EINVALs on `chmod 0600` and exits, so it
#     never becomes ready ("server did not become ready within 15s"). Point
#     the sockets at a container-local (non-mounted) path; herdr auto-creates
#     the parent. Sockets are ephemeral, so nothing needs to persist here —
#     config/plugins/sessions stay on the ~/.config/herdr bind mount.
ENV CHECKPOINT_DISABLE=1 \
    HERDR_SOCKET_PATH=/tmp/herdr/herdr.sock \
    HERDR_CLIENT_SOCKET_PATH=/tmp/herdr/herdr-client.sock \
    GOOGLE_WORKSPACE_CLI_KEYRING_BACKEND=file \
    SONARQUBE_CLI_KEYCHAIN_FILE=/home/toolbox/.sonar/sonarqube-cli/keychain.json \
    ATUIN_CONFIG_DIR=/home/toolbox/.local/share/atuin/config \
    CLOUDSDK_CORE_DISABLE_USAGE_REPORTING=true \
    CLOUDSDK_COMPONENT_MANAGER_DISABLE_UPDATE_CHECK=1 \
    CLOUDSDK_SURVEY_PROMPT_DISABLE=1
ENV PATH="/usr/local/go/bin:${PATH}"
# Per-user bun global bin in PATH.
ENV PATH="/home/toolbox/.bun/bin:${PATH}"

# From here on: the tail. What may live here, what may not, and why, is rule 2
# of the build-strategy header at the top of this file — not restated.
# `TestFinalStageInstallsNothingFromAPackageRegistry` holds it.

# zsh + fzf. OMZ + plugins arrive pre-cloned via fetch-omz above.
RUN --mount=type=cache,target=/var/cache/apt,sharing=locked,id=apt-cache \
    --mount=type=cache,target=/var/lib/apt/lists,sharing=locked,id=apt-lists \
    set -eux; \
      # The node-base image ships /etc/dpkg/dpkg.cfg.d/docker-clean (or
      # similar) with `path-exclude /usr/share/doc/*`, which silently strips
      # fzf's key-bindings.zsh + completion.zsh integration scripts at install
      # time. Without re-including them, our zshrc `source
      # /usr/share/doc/fzf/examples/*` lines no-op — fzf works as a binary
      # but Ctrl-R / Ctrl-T / Alt-C bindings stay dormant. The override
      # filename is lexically LAST in dpkg.cfg.d so it post-dates the slim
      # path-exclude rule. Applies only to fzf — every other tool's docs stay
      # stripped per upstream design. \
      echo 'path-include /usr/share/doc/fzf/examples/*' \
        > /etc/dpkg/dpkg.cfg.d/zz-keep-fzf-shellintegration; \
      apt-get update -qqy; \
      apt-get install -qqy --no-install-recommends zsh fzf; \
      mkdir -p /etc/zsh; \
      zsh --version; \
      fzf --version;
# pnpm via corepack. Cache mount on COREPACK_HOME so the pnpm tarball is
# served from cache across this layer's frequent rebuilds (36 bumps/6mo).
ARG PNPM_VERSION
RUN --mount=type=cache,target=/root/.cache/node/corepack,id=corepack-cache \
    set -eux; \
      corepack enable; \
      corepack prepare pnpm@${PNPM_VERSION} --activate; \
      pnpm --version; \
      pnpm completion zsh > /usr/share/zsh/vendor-completions/_pnpm;
# xterm-ghostty terminfo. Debian's ncurses can lag the entry Ghostty ships, so
# the image compiles its own. Bundled .src is a fully-resolved infocmp dump of
# the terminfo Ghostty itself ships (version in the .src provenance header) —
# no use= fragments to resolve.
RUN --mount=type=bind,source=xterm-ghostty.src,target=/tmp/xterm-ghostty.src \
    set -eux; \
    tic -x -o /usr/share/terminfo /tmp/xterm-ghostty.src
# System-level git settings that are properties of the git this image ships,
# not of any runtime mount — so they belong here rather than in entrypoint.sh
# (which registers what only the running container knows: safe.directory for
# bind mounts, the bridge credential helper). System scope, never --global:
# ~/.gitconfig is a host mount and must not be edited.
#
# safe.directory: the Homebrew clone is root-owned while the runtime UID is
# arbitrary. The entrypoint also registers the wildcard, which subsumes this —
# kept because that registration is deliberately non-fatal, and brew is the one
# thing in the image that breaks on every git call when it does not land.
#
# http.version: this git mis-reads the HTTP/2 response github returns to the
# POST /git-upload-pack that protocol v2 issues, so most HTTPS clones and
# fetches from github fail — reported as "expected flush after ref listing" or,
# misleadingly, as "could not read Username". Global rather than per host, and
# not to be narrowed: the fault is on git's side, so github is where it was
# found rather than the only place it can happen. Droppable once the base image
# carries a git that reads h2 correctly. The measurements behind all of that,
# including why it is pinned in fetch-base as well:
# → docs/internals/image-build.md#system-git-settings
RUN set -eux; \
    git config --system --add safe.directory /home/linuxbrew/.linuxbrew/Homebrew; \
    git config --system http.version HTTP/1.1

# User setup. Container runs --user <host-uid>:<host-gid>, so /home/toolbox
# made world-writable. Pre-create .cache/.config/.local/share so Docker
# doesn't auto-mkdir them as root:root 0755 (blocks sibling subdir writes).
# /etc/passwd + /etc/group world-writable: entrypoint injects runtime UID
# entry (OpenShift pattern; safe — ephemeral, no secrets).
# `usermod -d` WITHOUT `-m`: there is nothing left to relocate — fetch-omz now
# clones straight into /home/toolbox and its COPY lands after this layer, so
# `-m` would only move the node image's empty home on top of a directory this
# RUN is about to create (and `-m` refuses when the target exists anyway). The
# leftover /home/node is removed explicitly instead. Do NOT reintroduce `-m`:
# it would force the fetch-omz COPY back above the whole RUN tail (ADR 0002).
# `usermod -s /bin/zsh`: the inherited node image entry pointed at /bin/bash,
# which bash then fabricates as $SHELL from getpwuid() when the variable is
# unset. zsh is the only supported interactive shell — keep this entry, which
# entrypoint.sh re-points at the runtime UID and its fallback line, agreeing
# with ENV SHELL.
RUN set -eux; \
    usermod -l toolbox node; \
    groupmod -n toolbox node; \
    usermod -d /home/toolbox toolbox; \
    usermod -s /bin/zsh toolbox; \
    rm -rf /home/node; \
    mkdir -p \
      /home/toolbox/.npm-global \
      /home/toolbox/.toolbox-startup.d \
      /home/toolbox/.cache \
      /home/toolbox/.config \
      /home/toolbox/.local/share \
      /home/toolbox/.local/state \
      /home/toolbox/.toolbox/bridge; \
    chmod -R a+rwX /home/toolbox; \
    chmod 0666 /etc/passwd /etc/group; \
    rm -rf /tmp/node-compile-cache /tmp/v8-compile-cache-*

# Passwordless root for the disposable container. Runtime UID is the host's
# (--user <host-uid>) and takes the toolbox /etc/passwd entry at boot;
# the blanket `ALL` rule matches whatever UID lands, so `sudo apt-get update &&
# sudo apt install …` works without knowing it at build time (apt lists aren't
# baked — the `update` is required first). Safe-by-ephemerality: the container
# is AutoRemove, so anything installed at runtime vanishes on exit. Caveat:
# sudo writes into bind-mounted host paths (/workspace, ~/.toolbox/*) land as
# root:root on the host — escalate only for in-container/system state.
RUN set -eux; \
    printf '%s\n' \
      'Defaults !requiretty' \
      'Defaults !fqdn' \
      'ALL ALL=(ALL:ALL) NOPASSWD: ALL' \
      > /etc/sudoers.d/toolbox; \
    chmod 0440 /etc/sudoers.d/toolbox; \
    visudo -cf /etc/sudoers.d/toolbox

# Claude Code env knobs — runtime-only (the claude binary reads them at
# exec; no RUN consumes them), so the block sits after the RUN tail where
# a knob tweak re-runs zero layers:
#   DISABLE_UPDATES: blocks every CLI update — background auto-update and
#     a manual `claude update`/`claude install`, which then print a clear
#     refusal instead of failing on the root-owned /usr/local/lib install.
#     Upstream's switch for a CLI distributed through its own channel:
#     Renovate drives version bumps instead.
#   FORCE_AUTOUPDATE_PLUGINS: keeps plugin auto-update on although
#     DISABLE_UPDATES would otherwise switch it off too (the CLI checks this
#     flag first). Plugins live in the user-writable ~/.claude/plugins bind,
#     so their update path works.
#   DISABLE_FEEDBACK_COMMAND: removes /feedback (and /bug, /share, which
#     report through the same path) plus Claude-drafted feedback.
#   DISABLE_ERROR_REPORTING: opts out of crash/error reporting to Anthropic
#     (any non-empty value opts out — unset it to turn reporting back on).
#   CLAUDE_CODE_DISABLE_FEEDBACK_SURVEY: drops the "How is Claude doing?"
#     session survey, whose follow-up can upload the session transcript.
#     These three are granular privacy switches. Deliberately NOT set:
#     DISABLE_TELEMETRY and the CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC
#     umbrella — both also turn off feature-flag fetching, which drops the
#     flag-gated features (artifact comments, MCP tasks, account skill and
#     plugin sync, idle compaction, …) and Remote Control auto-connect. The
#     umbrella also makes Remote Control itself unavailable, and so does
#     DISABLE_TELEMETRY once the org requires Trusted Devices.
#     Telemetry is product analytics, not training data — the
#     model-improvement opt-out lives in the claude.ai account privacy
#     settings. Same reason the image-wide DO_NOT_TRACK=1 is stripped for
#     claude via the /usr/local/bin/claude wrapper (bin/claude):
#     claude reads it exactly like DISABLE_TELEMETRY. Full matrix:
#     docs/internals/privacy.md#claude-code-env-var-matrix
#   CLAUDE_CONFIG_DIR: the directory claude keeps settings, sessions,
#     plugins and credentials in. Pointed at the ~/.claude bind so
#     .credentials.json + .claude.json (which otherwise sits in $HOME) survive
#     container recreates, and OAuth with them.
#   USE_BUILTIN_RIPGREP=0: makes claude's search tools run the system `rg`
#     instead of the copy bundled in the npm package. The image ships apt
#     ripgrep (base layer), which the pin-everything policy prefers.
#   CLAUDE_BASH_MAINTAIN_PROJECT_WORKING_DIR: returns to the project dir
#     after every Bash call in the main session — kills cd-drift across tool
#     invocations.
#   BASH_DEFAULT_TIMEOUT_MS / BASH_MAX_TIMEOUT_MS: the timeout a foreground
#     Bash call gets when the model names none, and the most it may ask for.
#     Both raised above upstream's defaults: image builds and test suites run
#     inside the container routinely outlast them.
#   CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS: opt into agent teams (still
#     experimental upstream; the default in-process mode works without tmux).
#     Side effect: a subagent Claude names launches as a teammate, so a team
#     can form unasked. Per-user opt-out: "env" map in the
#     ~/.claude/settings.json bind overrides this.
#   CLAUDE_CODE_NEW_INIT: switch `/init` to the interactive flow — it first
#     asks which files to generate (CLAUDE.md, skills, hooks), then explores
#     the repo and writes them; without it /init writes a CLAUDE.md unasked.
#     Per-user opt-out: "env" map in the ~/.claude/settings.json bind
#     overrides this.
ENV DISABLE_UPDATES=1 \
    FORCE_AUTOUPDATE_PLUGINS=1 \
    DISABLE_FEEDBACK_COMMAND=1 \
    DISABLE_ERROR_REPORTING=1 \
    CLAUDE_CODE_DISABLE_FEEDBACK_SURVEY=1 \
    CLAUDE_CONFIG_DIR=/home/toolbox/.claude \
    USE_BUILTIN_RIPGREP=0 \
    CLAUDE_BASH_MAINTAIN_PROJECT_WORKING_DIR=1 \
    BASH_DEFAULT_TIMEOUT_MS=300000 \
    BASH_MAX_TIMEOUT_MS=1200000 \
    CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS=1 \
    CLAUDE_CODE_NEW_INIT=1

# pi env knobs. pi installs in the `fetch-pi` stage, but these cannot go there
# — `COPY --from` carries filesystem, not image metadata — so they live here,
# and here specifically: they are runtime-only, and after the RUN tail a knob
# tweak re-runs zero layers (same rationale as the claude block above).
#   PI_SKIP_VERSION_CHECK: the CLI lives under root-owned /usr/local/lib, so
#     `pi update self` can never succeed — skip the startup release poll and
#     let Renovate drive the pin, exactly like claude's DISABLE_UPDATES.
#   PI_TELEMETRY=0: pi does not honour the image-wide DO_NOT_TRACK, so the
#     opt-out has to be spelled in its own namespace.
ENV PI_SKIP_VERSION_CHECK=1 \
    PI_TELEMETRY=0

# LANG (not LC_ALL, so host env passthrough can still override the locale):
# debian-slim defaults to the POSIX locale, under which zsh's line editor
# cannot decode UTF-8 bytes (history entries, prompt glyphs) and renders each
# one as `<ffffffff>`. C.UTF-8 is built into glibc — no `locales` package.
# TZ is deliberately absent: the CLI injects the host's zone per session
# (fsx.Host.TZ), and an `env: { TZ: … }` entry overrides it. A bare `docker
# run` of the image stays on UTC. tzdata (base apt layer) is what lets the
# injected IANA name resolve.
# STARSHIP_LOG=error silences starship's warn-level noise on the prompt — the
# recurring `[WARN] - (starship::modules::kubernetes): Invalid KUBECONFIG` from
# a dangling current-context, plus residual git bind-mount timeout warnings.
# NB it only mutes the log line; the kube segment still renders the stale
# context name — hide the segment with PROMPT_HIDE_KUBE. Override for debugging
# via `env: { STARSHIP_LOG: warn }`. Why: docs/internals/shell-start.md#prompt-module-toggles
# SHELL: nothing else sets it in the container (zsh keeps it non-exported), so
# tools resolving their shell from $SHELL alone — herdr panes, tmux — fall back
# to dash and lose line editing. Value matches the passwd shell the entrypoint
# writes for the host UID. Why: docs/internals/shell-start.md#shell-in-the-image-env
ENV HOME=/home/toolbox \
    NPM_CONFIG_PREFIX=/home/toolbox/.npm-global \
    EDITOR=vi \
    KUBE_EDITOR=vi \
    STARSHIP_CONFIG=/etc/toolbox/starship.toml \
    STARSHIP_LOG=error \
    LANG=C.UTF-8 \
    SHELL=/bin/zsh
ENV PATH="/home/toolbox/.npm-global/bin:${PATH}"
# Per-user global bins for the remaining toolchains, each backed by its own
# bind mount (internal/mountplan/defaults.go) so runtime `go install`,
# `pnpm add -g` and `uv tool install` survive a container recreate:
#   - go: GOPATH defaults to $HOME/go, so the mount already persisted the
#     binaries — only the bin dir was missing from PATH.
#   - pnpm: PNPM_HOME drives both the global bin ($PNPM_HOME/bin) and the
#     content-addressable store, so one mount covers both.
#   - uv: UV_TOOL_DIR already defaults inside the mount; only the launchers
#     need moving off ~/.local/bin, which is not persisted.
# Declared HERE, below the tail, not beside the go/bun PATH entries above it:
# an ENV above the tail lands in the cache key of every RUN below it, and
# moving 12 substantial layers would trip the Invalidation Floor gate
# (MAX_LAYERS in .github/scripts/invalidation-floor.sh). Same reason the
# npm-global entry sits here. Why: docs/adr/0002-layer-ordering-by-invalidation-floor.md
# Like npm-global, these sit ahead of /usr/local/bin so a deliberate runtime
# install wins over the baked pin — see the shadow gotcha in
# .claude/rules/mounts.md.
ENV PNPM_HOME="/home/toolbox/.local/share/pnpm" \
    UV_TOOL_BIN_DIR="/home/toolbox/.local/share/uv/bin"
ENV PATH="/home/toolbox/go/bin:/home/toolbox/.local/share/pnpm/bin:/home/toolbox/.local/share/uv/bin:${PATH}"
# Homebrew on PATH for non-interactive `docker exec` too; interactive zsh
# additionally evals `brew shellenv` (idempotent w.r.t. this entry) for
# HOMEBREW_PREFIX/MANPATH/INFOPATH. Analytics off for privacy; auto-update off
# (pin-everything policy —
# also avoids the shallow-clone `brew update` trip on every install).
# ~/.local/bin LAST, for herdr-core's hc — docs/internals/image-build.md.
ENV PATH="/home/linuxbrew/.linuxbrew/bin:/home/linuxbrew/.linuxbrew/sbin:${PATH}:/home/toolbox/.local/bin" \
    HOMEBREW_NO_ANALYTICS=1 \
    HOMEBREW_NO_AUTO_UPDATE=1

# Static config/assets. COPY --link: independent layers, never re-triggered
# by parent-layer changes; --chmod restores exec bits (embed.FS strips to 0444).
# zshrc overrides the file the zsh package ships at /etc/zsh/zshrc.
COPY --link zshrc.sh /etc/zsh/zshrc
# Curated starship config. Per-user override via STARSHIP_CONFIG in a
# ~/.toolbox-startup.d/ hook.
COPY --link starship.toml /etc/toolbox/starship.toml
# Managed Claude Code statusline, baked read-only. init.d/35-statusline.sh
# force-points ~/.claude/settings.json `statusLine` at this path on every boot,
# so the prompt is image-owned policy — change it via a repo PR, not locally
# (a local edit is overwritten on the next shell start).
COPY --link --chmod=0755 statusline-command.sh /etc/toolbox/statusline-command.sh
# SSH host-key trust for git-over-ssh (issue #366). The ~/.ssh credential mount
# is read-only by design, so the Debian default (StrictHostKeyChecking=ask +
# read-only ~/.ssh/known_hosts) deadlocks: it prompts on first contact and
# can't persist the answer. accept-new + a writable known_hosts on the state
# mount fixes it without making the RO ssh mount writable. The smoke test
# asserts the policy is effective via `ssh -G`.
COPY --link ssh_config.toolbox /etc/ssh/ssh_config.d/10-toolbox.conf
# Image-wide agent instructions, one source for the three agents: Claude Code's
# managed-policy CLAUDE.md (loaded in every project, not excludable), the file
# the pi extension reads, and gen-codex-config's developer_instructions. The
# smoke test asserts each agent gets them.
COPY --link agent-instructions.md /etc/claude-code/CLAUDE.md
COPY --link agent-instructions.md /etc/toolbox/agent-instructions.md
COPY --link pi-agent-instructions.ts /usr/local/lib/toolbox/pi/agent-instructions.ts
COPY --link guardrails/agent-guardrails.ts /usr/local/lib/toolbox/pi/agent-guardrails.ts
COPY --link --chmod=0755 bin/pi /usr/local/bin/pi
# Claude Code wrapper (what it does: bin/claude); fetch-claude-code asserts
# the path it execs.
COPY --link --chmod=0755 bin/claude /usr/local/bin/claude
# Worktrunk's system config layer (Image Default): worktree hooks and commit
# message generation for every developer, below their own user config. The
# smoke test asserts wt loads it.
COPY --link worktrunk.toml /etc/xdg/worktrunk/config.toml
# Guarantee the drop-in is loaded: ssh uses the first-obtained value per
# keyword, so the Include must sit at the top of /etc/ssh/ssh_config (ahead of
# any built-in default) for accept-new to win. Debian's base config has it
# there, but make it explicit + idempotent rather than silently depending on
# upstream not moving it.
RUN grep -qxF 'Include /etc/ssh/ssh_config.d/*.conf' /etc/ssh/ssh_config \
    || sed -i '1i Include /etc/ssh/ssh_config.d/*.conf' /etc/ssh/ssh_config
COPY --link --chmod=0755 entrypoint.sh /usr/local/bin/entrypoint
# Per-tool init manifest.
COPY --link --chmod=0755 init.d/ /usr/local/lib/toolbox/init.d/
# Agent Topology owns agent roots, persistence gates and shared resources for
# init.d members and the managed statusline.
COPY --link --chmod=0644 bin/agent-topology-lib.sh /usr/local/lib/toolbox/agent-topology-lib.sh
COPY --link --chmod=0644 bin/worktrunk-markers-lib.sh /usr/local/lib/toolbox/worktrunk-markers-lib.sh
COPY --link --chmod=0755 bin/codex-hooks-check.sh /usr/local/lib/toolbox/codex-hooks-check.sh
# Explicit refresh of global skills and of the current repo's opted-in
# per-repo installers; nothing runs them at container start.
COPY --link --chmod=0755 bin/toolbox-refresh /usr/local/bin/toolbox-refresh
# Bridge shim transport, sourced by the xdg-open/code/proximo/paplay shims
# below (state-dir location + readiness checks + curl POST in one place).
COPY --link --chmod=0644 bin/bridge-lib.sh /usr/local/lib/toolbox/bridge-lib.sh
# Browser-bridge wrapper. Shadows /usr/bin/xdg-open (+synonyms) so URL
# opens hand off to host daemon via host.docker.internal; without the daemon
# it degrades to printing the URL (cf/wrangler/any OAuth CLI shells out to
# xdg-open; container has no browser).
COPY --link --chmod=0755 bin/xdg-open /usr/local/bin/xdg-open
# Browser-bridge editor shims. `code`/`codium` (codium = symlink, editor
# inferred from basename) translate /workspace paths to host paths via
# TOOLBOX_HOST_WORKSPACE and hand them to the daemon's /edit endpoint so the
# host editor opens them (container ships no GUI editor).
COPY --link --chmod=0755 bin/code /usr/local/bin/code
# Browser-bridge proximo shim. proximo itself runs on the host (its stack
# bind-mounts host paths); the shim forwards
# up/down/status/errors/skill/doctor/update/version plus their arguments to
# the daemon's /proximo endpoint and propagates output + exit code. install/uninstall/trust/config need host root and are rejected
# with a run-on-host hint; the shim self-gates on the proximo CA mount.
COPY --link --chmod=0755 bin/proximo /usr/local/bin/proximo
# Host Terminal Relay shim. The Herdr Core Shell's hc reaches no host
# terminal; this forwards ls/get/read/send to the daemon's /hc endpoint, which
# runs the host's hc under its own gate, and signs a send with the reply
# address. See ADR-0025.
COPY --link --chmod=0755 bin/hc-host /usr/local/bin/hc-host
# Bridge git credential helper. The container can't reach the host credential
# store (macOS Keychain / Linux secret-service); this forwards the git
# credential protocol to the daemon's /credential endpoint, where host `git
# credential` delegates to the host's configured helper. Registered in the
# system gitconfig by entrypoint.sh when the bridge is installed; exits 0 when
# absent so git falls back to prompting.
COPY --link --chmod=0755 bin/git-credential-toolbox /usr/local/bin/git-credential-toolbox
# Bridge sound shim. herdr runs in here but the image carries no audio backend
# and no player, so it answers to the first name herdr probes for (`paplay`,
# which nothing calls) and POSTs the MP3 bytes to the daemon's /sound endpoint,
# where the host plays them. Not a PulseAudio client — see the file header and
# ADR-0009.
COPY --link --chmod=0755 bin/paplay /usr/local/bin/paplay
# Stable path to Playwright's Chromium, exported as CHROME_PATH: the browser
# override that impeccable's URL scans (a design-review CLI agent skills install
# at runtime) and chrome-launcher tools read. Not IMPECCABLE_BROWSER: impeccable
# also opens its live overlay in that one, ahead of BROWSER (the host bridge)
# and the harness's own browser. Why: docs/internals/image-build.md.
COPY --link --chmod=0755 bin/playwright-chromium /usr/local/bin/playwright-chromium
ENV CHROME_PATH=/usr/local/bin/playwright-chromium
# proximo route projection. Reads the mounted effective-route inventory (legacy
# fallback: proximo.hosts labels over docker.sock) and rewrites a managed block
# pinning served bare + qualified names to host-gateway at startup and runtime.
COPY --link --chmod=0755 bin/proximo-hosts /usr/local/bin/proximo-hosts
# Android toolchain installer and its shell env (ADR 0017). The SDK, the
# Gradle JDK and the Foreign-Arch Runtime live in the android-sdk bind, never
# in the image; `android-sdk-install --accept-licenses` fills it, and zshrc
# sources android-env.sh, which exports ANDROID_HOME and ADB_SERVER_SOCKET
# once it is filled.
COPY --link --chmod=0755 bin/android-sdk-install.sh /usr/local/bin/android-sdk-install
COPY --link --chmod=0644 bin/android-env.sh /usr/local/lib/toolbox/android-env.sh
RUN set -eux; \
    ln -sf /usr/local/bin/xdg-open /usr/local/bin/sensible-browser; \
    ln -sf /usr/local/bin/xdg-open /usr/local/bin/gnome-open; \
    ln -sf /usr/local/bin/xdg-open /usr/local/bin/x-www-browser; \
    ln -sf /usr/local/bin/xdg-open /usr/local/bin/www-browser; \
    ln -sf /usr/local/bin/xdg-open /usr/local/bin/open; \
    ln -sf /usr/local/bin/code /usr/local/bin/codium; \
    # Credential-helper stubs: when the host ~/.gitconfig names a keychain
    # helper (osxkeychain/manager/libsecret), that binary is absent in the
    # image and git would print `'credential-<x>' is not a git command` before
    # falling through to our registered helper. Aliasing those names to the
    # bridge shim (it reads $1=op, ignores $0) makes the host config resolve
    # cleanly with zero warning. Only host-only helpers absent from the image —
    # NEVER the built-in `store`/`cache`, which ship with git and must keep
    # their real behaviour.
    ln -sf /usr/local/bin/git-credential-toolbox /usr/local/bin/git-credential-osxkeychain; \
    ln -sf /usr/local/bin/git-credential-toolbox /usr/local/bin/git-credential-manager; \
    ln -sf /usr/local/bin/git-credential-toolbox /usr/local/bin/git-credential-manager-core; \
    ln -sf /usr/local/bin/git-credential-toolbox /usr/local/bin/git-credential-libsecret; \
    # Foreign-Arch Runtime (ADR 0017): Google ships the Android host tools for
    # x86_64 only, and an x86_64 ELF names its loader at /lib64 and searches
    # /usr/lib/x86_64-linux-gnu. On arm64 both paths are free, so they become
    # zero-byte links through the android-sdk bind's atomic current generation,
    # dangling until android-sdk-install fills it; Rosetta runs what they resolve to
    # (/lib is already usr/lib, so the first link covers both multiarch
    # paths). NEVER on amd64: there the directory holds the real libraries
    # and /lib64 is the distro link to usr/lib64 (merged /usr).
    if [ "${TARGETARCH}" = "arm64" ]; then \
        ln -s /home/toolbox/.android-sdk/x86_64-runtimes/current /usr/lib/x86_64-linux-gnu; \
        ln -s /usr/lib/x86_64-linux-gnu /lib64; \
    fi
ENV BROWSER=xdg-open
# Runtime knobs for tools whose install now lives in a fetch stage. They sit
# here, below the tail, for the reason the Claude Code block already states: an
# ENV declared above a RUN busts that layer's cache on every knob tweak, and
# none of these affects an install that no longer happens in this stage.
# AZURE_CORE_COLLECT_TELEMETRY is set a second time inside fetch-azure, where it
# does a different job — silencing the telemetry subprocess that races the
# __pycache__ cleanup on qemu arm64 at build time.
ENV AZURE_CORE_COLLECT_TELEMETRY=false \
    WRANGLER_SEND_METRICS=false
# NPM_CONFIG_FUND/AUDIT: suppress the funding banner and the audit pass on a
# runtime `npm install` by the user — the image's own npm installs have all
# left for fetch stages.
ENV NPM_CONFIG_FUND=false \
    NPM_CONFIG_AUDIT=false
# Loopback OAuth CLIs (cf, wrangler, codex) call server.listen('localhost'); on
# Node 17+ `localhost` resolves to ::1 (IPv6) first, so they bind ::1:<port>. The
# loopback bridge (init.d/70-loopback-bridge.sh) forwards IPv4 127.0.0.1 only, so
# an ::1 listener never receives the OAuth callback (browser → ERR_EMPTY_RESPONSE,
# the CLI then times out waiting for the code). Force IPv4-first resolution so
# `localhost` binds 127.0.0.1, matching the bridge. The flag only reorders DNS
# results (Node <17 default); benign for every other Node process.
# See docs/commands.md#loopback-bridge.
ENV NODE_OPTIONS=--dns-result-order=ipv4first

# Fetched tools land here, BELOW the whole RUN tail. `COPY --link` builds each
# layer independently of the filesystem beneath it, so position does not change
# what they contain — but it decides what invalidates them. Declared above the
# tail (as they were until ADR 0002), a bump of any one of them re-ran every
# RUN below — half the image for a one-line change. Declared here, a bump
# moves exactly its own layer.
#
# Keep this block last, and keep it free of consumers: any RUN placed below
# that reads a file copied here drags that COPY back above the tail and undoes
# this for every tool. Completions are generated in the fetch stages for the
# same reason. The gate in docker-publish-reusable.yml counts moved layers.
COPY --link --from=fetch-kubectl  /out/ /
COPY --link --from=fetch-kubectx  /out/ /
COPY --link --from=fetch-helm     /out/ /
COPY --link --from=fetch-tofu     /out/ /
COPY --link --from=fetch-gh       /out/ /
COPY --link --from=fetch-glab     /out/ /
COPY --link --from=fetch-gws      /out/ /
COPY --link --from=fetch-atuin    /out/ /
COPY --link --from=fetch-docker   /out/ /
COPY --link --from=fetch-compose  /out/ /
COPY --link --from=fetch-starship /out/ /
COPY --link --from=fetch-jq       /out/ /
COPY --link --from=fetch-yq       /out/ /
COPY --link --from=fetch-bat      /out/ /
COPY --link --from=fetch-fd       /out/ /
COPY --link --from=fetch-eza      /out/ /
COPY --link --from=fetch-shellcheck /out/ /
COPY --link --from=fetch-shfmt    /out/ /
COPY --link --from=fetch-bun      /out/ /
COPY --link --from=fetch-uv       /out/ /
COPY --link --from=fetch-sonar    /out/ /
COPY --link --from=fetch-zoxide   /out/ /
COPY --link --from=fetch-worktrunk /out/ /
COPY --link --from=fetch-herdr    /out/ /
COPY --link --from=fetch-tini     /out/ /
COPY --link --from=fetch-go       /out/ /
COPY --link --from=fetch-guardrails /out/ /
COPY --link --from=fetch-gcloud   /out/ /
COPY --link --from=fetch-omz      /out/ /
COPY --link --from=fetch-brew     /out/ /
COPY --link --from=fetch-codegraph /out/ /
COPY --link --from=fetch-pi       /out/ /
COPY --link --from=fetch-oci      /out/ /
COPY --link --from=fetch-pre-commit /out/ /
COPY --link --from=fetch-azure    /out/ /
COPY --link --from=fetch-codex    /out/ /
COPY --link --from=gen-codex-config /out/ /
COPY --link --from=fetch-playwright /out/ /
COPY --link --from=fetch-wrangler /out/ /
COPY --link --from=fetch-typescript /out/ /
COPY --link --from=fetch-pyright  /out/ /
COPY --link --from=fetch-cf       /out/ /
COPY --link --from=fetch-playwright-cli /out/ /
COPY --link --from=fetch-claude-code /out/ /
COPY --link --from=fetch-graphify /out/ /
USER toolbox
WORKDIR /workspace
ENTRYPOINT ["/usr/bin/tini", "-g", "--", "/usr/local/bin/entrypoint"]
# See the fetch-tini stage comment for why CMD is `sleep infinity` rather
# than a shell. It applies to a bare `docker run` of this image only: every
# `toolbox shell` overrides it with the resolved shell as Config.Cmd
# (sessionplan.ResolveShellCmd), which is what actually runs under tini.
CMD ["sleep", "infinity"]
