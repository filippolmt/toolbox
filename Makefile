# `make build` tags the runtime image directly with the canonical registry
# reference (see internal/imageref/imageref.go::DefaultRegistryImage) so a freshly
# built image is the one `./toolbox shell` resolves locally without any
# retag step. CI / GHCR push the same tag — locally-built and registry-built
# share the namespace by design. Run `docker pull` to restore the upstream
# image after a local rebuild.
IMAGE := ghcr.io/filippolmt/toolbox
TAG   := latest
FULL  := $(IMAGE):$(TAG)
# Second tag on every local build. No registry serves it, so a pull or a
# background prefetch that re-points FULL leaves it on the image just built:
# the targets that build and then use the image read this one.
LOCAL := toolbox-local:build
# A linked worktree builds under its own tags: worktrees share one daemon, so a
# shared LOCAL is clobbered by a parallel build, and FULL would replace the
# image `./toolbox shell` runs. There `make build` tags only LOCAL unless FULL
# (or IMAGE / TAG) is passed on the command line; the gates then take
# FULL=<the LOCAL it printed>. The tag is the worktree directory's basename,
# cut to a valid Docker tag.
WORKTREE := $(shell git rev-parse --git-dir 2>/dev/null | grep -q '/worktrees/' && basename "$(CURDIR)" | sed -e 's/[^A-Za-z0-9_.-]/-/g' -e 's/^[.-]*//' | cut -c1-100)
ifneq ($(WORKTREE),)
LOCAL := toolbox-local:$(WORKTREE)
endif
BUILD_TAGS := $(if $(and $(WORKTREE),$(if $(filter command line,$(origin FULL) $(origin IMAGE) $(origin TAG)),,x)),,-t $(FULL)) -t $(LOCAL)
# BuildKit registry cache published by CI (docker-publish-reusable.yml, mode=max), one
# ref per arch (`$(CACHE_REF)-amd64`, `-arm64`); BuildKit uses whichever matches
# the daemon's platform. Seeding from it makes the
# first local build (or a rebuild after an upstream bump) mostly a layer pull.
# Cache-import failures are non-fatal warnings, so offline builds still work.
# Override: `make build CACHE_REF=...`.
CACHE_REF := $(IMAGE):buildcache-main

# Go toolchain runs inside a container so Go is not required on the host.
# A named Docker volume caches the module + build cache across runs: /go is the
# GOPATH (module cache in /go/pkg/mod) and GO_CACHE_ENV puts the compile and
# lint caches inside the same volume. Without that they would default to paths
# under the image's /root, which every --rm target throws away — they have to
# live in the volume or they do not live at all.
#
# GO_VERSION is the Go toolchain the *runtime image* is built with: the
# `toolchain` directive in go.mod (Renovate-bumped by default), falling back to
# the `go` directive when no toolchain line is present. It reaches the image as
# a --build-arg naming a tarball on go.dev, which exists the moment the release
# does — same for CI's setup-go, which resolves go.mod against the Go release
# index. So this stays derived, in go-version.sh: the image workflows read it too.
GO_VERSION      := $(shell .github/scripts/go-version.sh)
# GO_IMAGE is deliberately NOT derived from GO_VERSION. Docker Hub publishes a
# golang:<patch> tag days after the Go release lands in the index, so deriving
# the tag turned a green Renovate go.mod bump into a broken `make go-test` on
# main (`golang:1.26.6: not found` while go.mod already said go1.26.6). Pinning
# it here puts the tag under Renovate's *docker* datasource, which can only
# open the bump once the image actually exists. A gap between the two is
# harmless: GOTOOLCHAIN fetches the newer toolchain inside the container.
# Bumped by the GO_IMAGE_VERSION customManager in renovate.json (docker
# datasource, package golang) — that manager is what does the work; do not add
# an inline `# renovate:` directive here, it would be a second, dead mechanism.
GO_IMAGE_VERSION := 1.27.5
GO_IMAGE        := golang:$(GO_IMAGE_VERSION)
GOLANGCI_VERSION := v2.16.0
GOLANGCI_IMAGE  := golangci/golangci-lint:$(GOLANGCI_VERSION)-alpine
ACTIONLINT_VERSION := 1.7.12
GO_MOD_VOL      := toolbox-gomod
DOCKERGATE_IMAGE := toolbox-dockergate:$(or $(WORKTREE),local)
GOTEST_IMAGE    := toolbox-gotest:local
# When running inside a toolbox shell we are talking to the host daemon over
# the bind-mounted socket (DooD): the literal in-container path ($(CURDIR),
# usually /workspace) is not resolvable by that daemon. Fall back to the
# absolute host path exposed via TOOLBOX_HOST_WORKSPACE when it is set.
# TOOLBOX_HOST_WORKSPACE is the host path of the *workspace root* — the
# directory `toolbox shell` was opened from — which is the repo only when the
# shell was opened here. Open it one level up and every containerised target
# would mount the parent and fail with a misleading "module not found" /
# "README.md not found". /workspace is that root inside the container, so the
# suffix $(CURDIR) carries below it is exactly what the host path is missing.
# Both conditions are needed, and each covers a case the other cannot:
#   - the /workspace prefix, because a CURDIR outside /workspace is already a
#     host path — the workspace mirror bind (mountplan.WorkspaceMirrorPath) is
#     the shell's WorkingDir whenever it exists, so `cd` below it leaves CURDIR
#     host-valid — and rewriting it to the workspace root is what mounted the
#     parent and produced the misleading failure;
#   - TOOLBOX_HOST_WORKSPACE being set, because in a container predating that
#     var there is nothing to prefix with, and the translation would yield the
#     bare $(patsubst) remainder (`/workspace` alone yields the empty string,
#     i.e. `-v "":/src`).
# Neither holding, CURDIR is the honest answer.
HOST_SRC        := $(if $(and $(TOOLBOX_HOST_WORKSPACE),$(filter /workspace%,$(CURDIR))),$(TOOLBOX_HOST_WORKSPACE)$(patsubst /workspace%,%,$(CURDIR)),$(CURDIR))
# No translation reaches a CURDIR on the container's own root filesystem (an
# agent scratchpad, /tmp): the host has no such path, so the daemon binds an
# empty directory and Go fails with a misleading "does not contain main
# module". findmnt names "/" as the mount holding such a path, a host bind its
# own target. HOST_SRC turns into an error only when a recipe expands it, so
# targets that mount nothing (help, build) keep working; scratch refuses too,
# since the host path it prints would not exist. That laziness holds only while
# every variable built on HOST_SRC (GO_MOUNT, GO_RUN) stays recursive (`=`): a
# `:=` one expands the error at parse time and breaks every target.
#
# Coverage: the root filesystem only (a tmpfs or named volume still passes),
# and off where findmnt is missing.
CURDIR_MOUNT    := $(if $(TOOLBOX_HOST_WORKSPACE),$(shell findmnt -n -o TARGET -T "$(CURDIR)" 2>/dev/null))
ifeq ($(CURDIR_MOUNT),/)
HOST_SRC         = $(error $(CURDIR) lives on the container filesystem, which the host Docker daemon cannot see: a bind mount of it would be silently empty. Run make from a checkout under $(TOOLBOX_HOST_WORKSPACE))
endif

# Shared docker-run fragments. Every Go-side target reuses GO_MOUNT and
# GO_CACHE_ENV; the toolchain targets add GO_BUILD_ENV on top (the linter runs
# a different image and must not inherit GOFLAGS=-mod=mod, which would let a
# lint run rewrite go.mod). CGO is off by default (race detector opt-in adds it
# back).
#
# GO_CACHE_ENV is what keeps the compile caches inside the volume: every target
# runs --rm, so a cache left at the image's default under /root is discarded
# the moment the container exits. GOCACHE covers `go build`/`go test` and the
# type-checking golangci-lint does; GOLANGCI_LINT_CACHE covers the linter's own
# analysis cache, which is the larger half of a repeat `make go-lint`.
GO_MOUNT     = -v "$(HOST_SRC)":/src -v $(GO_MOD_VOL):/go -w /src
GO_CACHE_ENV := -e GOCACHE=/go/build-cache -e GOLANGCI_LINT_CACHE=/go/golangci-cache
GO_BUILD_ENV := -e GOFLAGS="-mod=mod -buildvcs=false" $(GO_CACHE_ENV)
GO_RUN       = docker run --rm $(GO_MOUNT) $(GO_BUILD_ENV) -e CGO_ENABLED=0 $(GO_IMAGE)
# Test targets run in GOTEST_IMAGE: the pinned golang image plus the
# interpreters the shell-driven tests execute (.github/gotest.Dockerfile).
GO_TEST_RUN  = docker run --rm $(GO_MOUNT) $(GO_BUILD_ENV) -e CGO_ENABLED=0 $(GOTEST_IMAGE)
GO_TEST_TAGS = $(if $(TAGS),-tags "$(TAGS)")
GO_COVERAGE_FILE := dist/.scratch/coverage.out
GO_COMPLEXITY_PATCH := dist/.scratch/complexity.patch
BASE ?= origin/main
# Keep the workflow as the threshold's single source of truth; an empty answer
# makes go-coverage fail closed before it runs the suite.
COVERAGE_MIN := $(shell awk -F"'" '/^[[:space:]]+COVERAGE_MIN:/{print $$2; exit}' .github/workflows/ci.yml)

.PHONY: go-dockergate go-dockergate-image go-test-image scratch build test smoke-one smoke-asset test-graphify-hooks shell shell-bash clean help go-build go-build-macos go-test go-coverage go-test-one go-vet go-test-verbose go-fmt go-lint go-lint-new go-preflight go-check gates check-devtools go-shell go-clean-cache go-run go-run-clean test-host-share check-links check-agent actionlint update-skills

build: ## Build the toolbox runtime image (tags: ghcr.io/filippolmt/toolbox:latest + toolbox-local:build; a linked worktree: toolbox-local:<worktree> only)
	@echo "build tags:$(subst -t , ,$(BUILD_TAGS))"
	@# make's shell function drops go-version.sh's exit status; an empty build arg would override the Dockerfile default.
	@test -n "$(GO_VERSION)" || { echo "build: GO_VERSION is empty (go-version.sh's error is above)" >&2; exit 1; }
	docker buildx build -f internal/build/assets/Dockerfile $(BUILD_TAGS) \
	  --build-arg GO_VERSION=$(GO_VERSION) \
	  --cache-from type=registry,ref=$(CACHE_REF)-amd64 \
	  --cache-from type=registry,ref=$(CACHE_REF)-arm64 \
	  --load internal/build/assets

test: build ## Build the image and run the smoke test
	internal/build/assets/smoke-test.sh $(LOCAL)

smoke-one: ## Run one smoke-test check against this container's tools, no image build (CHECK="<check name>")
	@test -n "$(CHECK)" || { echo 'smoke-one: set CHECK="<check name>"' >&2; exit 1; }
	bash .github/scripts/smoke-one.sh "$(CHECK)"

smoke-asset: ## Run one zsh smoke check against the image with this tree's single-file assets layered on (CHECK="<check label>"; FULL=... picks the image; ZSHRC=<file> to try a mutated zshrc)
	@test -n "$(CHECK)" || { echo 'smoke-asset: set CHECK="<check label>"' >&2; exit 1; }
	ZSHRC="$(ZSHRC)" bash .github/scripts/smoke-asset.sh "$(CHECK)" "$(FULL)"

test-graphify-hooks: ## Test graphify git hooks in the existing image (FULL=... overrides it; no build)
	bash .github/scripts/test-graphify-hooks.sh "$(FULL)"

test-host-share: build ## Build the image and rebase on a real Host Share bind (macOS Docker Desktop only)
	.github/scripts/host-share-git-rewrite.sh $(LOCAL)

shell: build ## Build the image and open an interactive zsh shell in it
	docker run --rm -it $(LOCAL) zsh

shell-bash: build ## Build the image and open an interactive bash shell (override default zsh)
	docker run --rm -it $(LOCAL) bash

clean: ## Remove the toolbox image (the tags make build writes here)
	docker rmi$(subst -t , ,$(BUILD_TAGS)) 2>/dev/null || true

# Offline = relative links + #fragment anchors only; external URLs are never
# checked, so the target works air-gapped and can't flake on third-party
# downtime. docs/superpowers is gitignored historical material — excluded.
LYCHEE_IMAGE := lycheeverse/lychee:latest

check-links: ## Validate Markdown links and anchors offline (lychee in Docker)
	docker run --rm -w /input -v "$(HOST_SRC)":/input $(LYCHEE_IMAGE) \
	  --offline --include-fragments --no-progress \
	  --exclude-path docs/superpowers \
	  README.md CLAUDE.md CONTRIBUTING.md CONTEXT.md CODING_STANDARDS.md docs .claude/rules .claude/skills

# The image carries shellcheck, which lints the `run:` blocks.
actionlint: ## Lint the GitHub Actions workflows (actionlint in Docker)
	docker run --rm -w /repo -v "$(HOST_SRC)":/repo rhysd/actionlint:$(ACTIONLINT_VERSION) -color

gates: ## List the pre-push gates CI would run for what changed since BASE (default origin/main), uncommitted work included
	python3 .github/scripts/pre-push-gates.py --base "$(BASE)"

check-devtools: ## Test local development targets and coverage preflight
	node --test .github/scripts/*.test.mjs
	find .github/scripts -name '*.sh' -print0 | xargs -0 shellcheck

check-agent: ## Test project agent extensions
	node --test .pi/tests/*.test.ts

# Refresh the vendored third-party skills recorded in skills-lock.json to their
# latest upstream versions (source of truth = the lockfile). Needs node/npx on
# the host; no container — these are agent skills, not part of the Go/image build.
update-skills: ## Update vendored skills (skills-lock.json) to latest upstream
	npx --yes skills@latest update --project --yes

scratch: ## Create a Git- and Go-ignored scratch directory and print its host path
	@mkdir -p "dist/.scratch"
	@printf '%s\n' "$(HOST_SRC)/dist/.scratch"

help: ## Show available targets
	@grep -E '^[a-zA-Z_-]+:.*##' $(MAKEFILE_LIST) | awk -F ':.*## ' '{printf "  %-18s %s\n", $$1, $$2}'

# --- Go CLI (containerised) ---
BINARY := toolbox

# Cross-compile for the host so the binary is runnable after `make go-build`.
# The build still happens inside the Linux golang container, but GOOS/GOARCH
# target the host's platform (darwin/arm64 on M-series Macs, linux/amd64 on
# typical CI runners, …).
#
# uname runs wherever make runs, so from INSIDE a toolbox shell it reports the
# container (linux) and the build would silently yield a binary the host cannot
# execute. TOOLBOX_HOST_OS / TOOLBOX_HOST_ARCH carry the real values across that
# boundary — sessionplan injects them in every shell, read off the CLI's own
# runtime.GOOS/GOARCH — the same trick HOST_SRC plays with
# TOOLBOX_HOST_WORKSPACE. uname stays the fallback, for a native host terminal
# and for a container created before those vars existed.
HOST_OS    := $(if $(TOOLBOX_HOST_OS),$(TOOLBOX_HOST_OS),$(shell uname -s | tr '[:upper:]' '[:lower:]'))
HOST_ARCH  := $(if $(TOOLBOX_HOST_ARCH),$(TOOLBOX_HOST_ARCH),$(shell uname -m | sed -e 's/x86_64/amd64/' -e 's/aarch64/arm64/'))

# MACOS_ARCH is what go-build-macos targets. arm64 covers every M-series Mac;
# override it for an Intel one (`make go-build-macos MACOS_ARCH=amd64`).
MACOS_ARCH ?= arm64

# A local build keeps Version `dev` and stamps the commit (`-dirty` with
# uncommitted changes) and the UTC build time, so `toolbox version` and the
# bridge's /healthz tell two rebuilt checkouts apart. Recursive `=`: git and
# date run only when go-build expands them, not on every make invocation.
VERSION_PKG  := github.com/filippolmt/toolbox/internal/version
BUILD_COMMIT  = $(or $(shell git rev-parse --short HEAD 2>/dev/null),none)$(shell git status --porcelain 2>/dev/null | grep -q . && echo -dirty)
BUILD_DATE    = $(shell date -u +%Y-%m-%dT%H:%M:%SZ)

go-build: ## Build the Go CLI binary for the host platform
	$(GO_RUN) env GOOS=$(HOST_OS) GOARCH=$(HOST_ARCH) go build -ldflags "-X $(VERSION_PKG).Commit=$(BUILD_COMMIT) -X $(VERSION_PKG).Date=$(BUILD_DATE)" -o $(BINARY) .

# Delegates to go-build rather than repeating its recipe, so the two can never
# drift on flags (GOFLAGS, CGO, -o). With TOOLBOX_HOST_OS in the env go-build
# already targets macOS on its own; this stays as the explicit override, for a
# container predating that var and for building a macOS binary from elsewhere.
go-build-macos: ## Build the Go CLI binary for macOS explicitly, ignoring the detected host (arch: MACOS_ARCH, default arm64)
	$(MAKE) go-build HOST_OS=darwin HOST_ARCH=$(MACOS_ARCH)

go-test-image: ## Build the local Go test runner (pinned golang image + jq, zsh)
	docker build -q -f .github/gotest.Dockerfile --build-arg GO_IMAGE="$(GO_IMAGE)" -t "$(GOTEST_IMAGE)" .github >/dev/null

go-test: go-test-image ## Run Go tests inside a golang container
	$(GO_TEST_RUN) go test ./... $(GO_TEST_TAGS) -count=1

go-coverage: scratch go-test-image ## Run Go tests and enforce CI's total coverage floor
	@test -n "$(COVERAGE_MIN)" || { echo 'COVERAGE_MIN not found in .github/workflows/ci.yml' >&2; exit 2; }
	$(GO_TEST_RUN) sh -ec 'go test ./... $(GO_TEST_TAGS) -count=1 -coverprofile=$(GO_COVERAGE_FILE) -covermode=atomic; \
		total=$$(go tool cover -func=$(GO_COVERAGE_FILE) | awk '\''/^total:/{print $$3}'\'' | tr -d '\''%'\''); \
		echo "total coverage: $${total}% (floor $(COVERAGE_MIN)%)"; \
		if awk -v t="$$total" -v m="$(COVERAGE_MIN)" '\''BEGIN{exit !(t+0 < m+0)}'\''; then \
			echo "total coverage $${total}% is below the $(COVERAGE_MIN)% floor" >&2; exit 1; \
		fi'

go-test-one: go-test-image ## Run one package's Go tests (PKG=./internal/pkg; optional RUN=TestName, TAGS=...)
	@test -n "$(PKG)" || { echo 'PKG is required' >&2; exit 2; }
	$(GO_TEST_RUN) go test "$(PKG)" -run '$(RUN)' $(GO_TEST_TAGS) -count=1

go-vet: ## Compile every package and its tests and run go vet, without running tests (optional TAGS=...)
	$(GO_RUN) go vet $(GO_TEST_TAGS) ./...

go-dockergate-image: ## Build the local daemon-test runner using the pinned Go and existing runtime images
	docker image inspect "$(FULL)" >/dev/null
	docker build -f .github/dockergate.Dockerfile --build-arg GO_IMAGE="$(GO_IMAGE)" \
	  --build-arg RUNTIME_IMAGE="$(FULL)" -t "$(DOCKERGATE_IMAGE)" .github

go-dockergate: go-dockergate-image ## Run daemon gates against FULL without rebuilding it (optional PKG=... RUN=... GATE_COUNT=N to repeat a flaky gate)
	GATE_COUNT="$(GATE_COUNT)" bash .github/scripts/go-dockergate.sh "$(HOST_SRC)" "$(FULL)" "$(DOCKERGATE_IMAGE)" \
	  '$(if $(RUN),$(RUN),.)' $(if $(PKG),"$(PKG)",./internal/container/ ./internal/imagereclaim/)

go-test-verbose: go-test-image ## Run Go tests with -v and race detection (requires CGO)
	docker run --rm $(GO_MOUNT) $(GO_BUILD_ENV) $(GOTEST_IMAGE) go test -v -race ./... $(GO_TEST_TAGS)

go-fmt: scratch ## Format surviving Git-selected Go files inside a golang container
	git -c safe.directory="$(CURDIR)" ls-files -z --cached --others --exclude-standard -- '*.go' > dist/.scratch/go-format-files
	docker run --rm -i $(GO_MOUNT) $(GO_BUILD_ENV) -e CGO_ENABLED=0 $(GO_IMAGE) \
	  bash .github/scripts/format-go.sh < dist/.scratch/go-format-files

# Absolute path, not bare `golangci-lint`: GO_MOUNT binds the shared GOPATH
# volume over /go, and the image PATH lists /go/bin before /usr/bin, so a stray
# golangci-lint left in the volume's /go/bin would shadow the image's own binary
# (and can be a wrong-arch build → `exec: no such file`).
go-lint: ## Run golangci-lint inside a container
	docker run --rm $(GO_MOUNT) $(GO_CACHE_ENV) $(GOLANGCI_IMAGE) /usr/bin/golangci-lint run ./...

go-lint-new: scratch ## Check cognitive complexity in changed functions (BASE=ref; default origin/main)
	python3 .github/scripts/complexity-patch.py --base "$(BASE)" > "$(GO_COMPLEXITY_PATCH)"
	docker run --rm $(GO_MOUNT) $(GO_CACHE_ENV) \
	  -e GIT_CONFIG_COUNT=1 -e GIT_CONFIG_KEY_0=safe.directory -e GIT_CONFIG_VALUE_0=/src \
	  $(GOLANGCI_IMAGE) /usr/bin/golangci-lint run --enable-only=gocognit --new-from-patch="$(GO_COMPLEXITY_PATCH)" ./...

go-preflight: go-coverage go-lint-new ## Check new-code complexity and estimate delta coverage (BASE=ref)
	python3 .github/scripts/new-code-coverage.py "$(GO_COVERAGE_FILE)" --base "$(BASE)" --minimum "$(COVERAGE_MIN)" --warn-only

go-check: go-coverage go-lint go-lint-new ## Go gate: run CI's coverage-enforced tests, linter and changed-function complexity check (BASE=ref; run `make test` too when the change touches the image)

go-shell: ## Open a shell in the golang container for ad-hoc commands
	docker run --rm -it $(GO_MOUNT) $(GO_BUILD_ENV) -e CGO_ENABLED=0 $(GO_IMAGE) bash

# Discards everything the volume holds: the module cache and, since GO_CACHE_ENV
# points them inside it, the Go build cache and the golangci-lint analysis cache
# — so the next target recompiles and re-analyses from zero.
go-clean-cache: ## Remove the shared Go module/build cache volume
	docker volume rm $(GO_MOD_VOL) 2>/dev/null || true

# go-run / go-run-clean are HOST-ONLY dogfood targets. Building the CLI and
# then invoking it from inside a toolbox shell re-enters DooD and hits the
# same bind-mount surprise the CLI itself is trying to smooth over, so these
# are meant to be run from a native host terminal.
go-run: go-build ## Build the CLI and open a toolbox shell via the freshly built binary (host-only)
	./$(BINARY) shell

go-run-clean: go-build ## Like go-run but stop the existing container first so ContainerCreate-time changes (Env, mounts) take effect
	-./$(BINARY) stop
	./$(BINARY) shell
