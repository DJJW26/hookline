# Contributing to Hookline

Start with the [documentation map](docs/README.md), [architecture](docs/ARCHITECTURE.md),
and [AGENTS.md](AGENTS.md) for the code map and invariants. Report security
issues through the [security policy](SECURITY.md), without public details.

## Build and verify

The current checkout requires Go 1.24.0 or later. CI checks that minimum
with automatic toolchain downloads disabled. The current release workflow
uses the toolchain in `go.mod`. Run from the repository root:

```sh
go test ./...
go vet ./...
go test -run '^$' -bench . -benchtime 1x ./...
go build ./cmd/hookline
```

Format Go changes with `gofmt`. CI also checks `go mod tidy -diff`,
`golangci-lint run`, the race detector on Windows, macOS, and Linux, and
short fuzz runs. The race detector requires cgo and a working C compiler.
Use temporary directories, synthetic payloads, test secrets, and loopback
receivers. Set an isolated `HOOKLINE_DATA_DIR` for manual smoke checks.

Use table-driven tests for core behavior and `httptest` receivers for
replay byte and signature checks. TUI regression tests should drive
`Model.Update` and inspect `View` with helpers in `internal/ui/app_test.go`.
Check resize and truncation when changing rendering. For terminal-specific
input or output, also smoke-test a native terminal.

## Extension points

| Change | Where to start | Verification |
|---|---|---|
| Provider | Descriptor registry in `internal/sign/sign.go` | Fixed independent signature vector and replay signing test; declare signature and fixture metadata headers |
| Theme | `Theme` value and `Register` in `internal/style/theme.go` | Theme rendering and low-color/mono checks |
| Inspector tab | `detailTabs` in `internal/ui/detail.go` | Navigation, preview predicate, resize, and descriptor tests |
| Body presentation | `bodyRenderers` in `internal/ui/body_renderers.go` | Classification precedence, preview, and editor suffix tests |
| Setting | `internal/config/config.go`, session operations, CLI wiring, `internal/ui/settings.go` | Precedence, validation, persistence failure, and overlay tests; never persist secrets |

Keep package boundaries and stale-result identity checks intact. A setting
may cross configuration, CLI, session, and UI boundaries; inspect all of
those rather than assuming that adding a menu entry completes it.

## Documentation and releases

Describe released behavior in the README and unreleased behavior in
[CHANGELOG.md](CHANGELOG.md#unreleased) and [docs/SOURCE.md](docs/SOURCE.md).
Keep numeric source defaults in the [limits table](docs/SOURCE.md#limits).
Preserve historical verification evidence. The roadmap tracks open work.

CI uses pinned Lychee 0.24.2 to check local Markdown files and anchors,
without checking external URLs. With that version installed, run:

```sh
lychee --offline --include-fragments --no-progress './**/*.md'
```

Before tagging, move reviewed changes from Unreleased into a dated
`## [vX.Y.Z] - YYYY-MM-DD` section and update the README for that release.
The release workflow extracts exactly that section with
`python scripts/release_notes.py vX.Y.Z`; missing or empty notes fail the
build. Keep existing `docs/releases/` notes as historical records. New
release notes use the changelog. Verification and publication remain
separate. The tagged workflow requires native smoke tests, CI, and the Go
vulnerability scan before attestation and publication.
[Release candidate](docs/RELEASE_CANDIDATE.md)
