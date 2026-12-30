# Contributing

## Commits & PRs

- Conventional-commits style: `feat:`, `fix:`, `chore:`, `docs:`, `refactor:`…
- **No `Co-Authored-By: Claude` / Anthropic trailer** on commits.
- Branches: `feat/<slug>`, `fix/<slug>`. Renovate owns `renovate/*`.
- PRs merged to `main` trigger the Docker image publish workflow.

## Local development

Go is **not** installed on the host — every Go command runs inside a `golang` container via the Makefile (a cache volume keeps module downloads warm). The runtime image builds the same way. Common targets:

| Target | What it does |
|--------|--------------|
| `make go-test` | Run the Go test suite. |
| `make go-lint` | Run `golangci-lint` (CI-matched config). |
| `make go-run` | Build the CLI and open `toolbox shell`. |
| `make build` / `make test` | Build the runtime image / build + smoke-test it. |
| `make test-host-share` | Build the image and rebase on a real Host Share bind — Mac with Docker Desktop only, no CI equivalent. |

Before pushing, mirror the PR CI: `make go-check` runs the same `go test` + `golangci-lint` checks as `.github/workflows/ci.yml`, including the cognitive-complexity check on the functions you changed (against `BASE`, default `origin/main`), and `make test` covers the Docker smoke-test that runs separately in `.github/workflows/docker-ci.yml`. `make gates` lists every gate the paths you touched need; architecture notes live in [`CLAUDE.md`](CLAUDE.md).

## Release flow

- Push a `v*` tag → `.github/workflows/release.yml` runs GoReleaser, publishes GitHub release assets, and pushes the Homebrew formula to `filippolmt/homebrew-tap` (needs `HOMEBREW_TAP_TOKEN`).
- Push to `main` → `.github/workflows/docker-publish.yml` builds multi-arch (amd64+arm64), smoke-tests each arch on its native runner, then pushes `ghcr.io/filippolmt/toolbox:{latest,sha-<short>}`. It runs on a push that touches the image assets or the publish pipeline, and on a `go.mod` change only when `GO_VERSION` moves: a `toolchain` bump republishes `:latest`, a `require`-only bump does not. `.github/scripts/publish-gate.sh` decides a `go.mod`-only push against the head of the workflow's last successful run, so a cancelled or failed publish is never taken for done; a manual `workflow_dispatch` always publishes. The trade-off: a `require`-only push still starts a run, and the per-ref group cancels a publish in flight; the gate then republishes that change, at the cost of a restarted build, and a cancel during the manifest push leaves `:latest` wherever that push got to until the republish lands.
- The same `v*` tag also runs `.github/workflows/docker-release.yml`: its `cancel-main-publish` job cancels any in-flight main publish, then it builds the image and pushes the semver tags and `latest`. A main publish shown as *cancelled* right after a tag is that job, not a failure — follow the release run instead. Check `git ls-remote --tags origin` before tagging: a tag already pushed from another machine does not show up locally until a fetch.
- PR CI (`.github/workflows/ci.yml`) runs `go test` + `golangci-lint` on every PR, docs-only ones included, because its jobs are required status checks on `main` and a path-filtered workflow never reports them; the Docker smoke-test runs in `.github/workflows/docker-ci.yml` on image-affecting changes. Run `make go-check` locally to mirror the Go CI in one pass, `make actionlint` when a workflow changes (the `lint` job runs it too), or `make go-test` / `make go-lint` individually for faster feedback.
- The `test` job in `ci.yml` fails below 80% total coverage; `make go-check` reproduces that floor (through `make go-coverage`). Coverage of the lines a PR changes is reported, not enforced.
