# Working on Hookline

Hookline is a local-first Go CLI and terminal UI for capturing webhooks,
inspecting deliveries, replaying exact or edited requests, and turning
reviewed captures into repeatable tests. The module is
`github.com/DJJW26/hookline`. The checkout supports Go 1.24.0 and later.
The release workflow builds with the Go toolchain pinned in `go.mod`.

The latest local release tag is `v0.3.0`. Check the tag when documenting
what users get from released binaries.

Use independent judgment when choosing how to carry out a request. If a
requested approach is counterproductive or a better option materially improves
the result, explain the tradeoff and propose the better approach.

## Find the code you need

| Change | Start here | Related code and tests |
|---|---|---|
| CLI flags and TUI wiring | `cmd/hookline/main.go` | `main_test.go` in the same directory |
| Scripted capture inspection | `cmd/hookline/inspect.go`, `internal/store/inspect.go` | Read-only and metadata-first, including during an active capture session |
| Session startup and shutdown | `internal/app/session.go` | `session_test.go` and `config_shutdown_test.go` in the same directory |
| Configuration precedence, data directory, saved preferences | `internal/config/config.go` | `config_test.go` in the same directory. The session serializes writes under its data-directory lease. |
| HTTP capture, body limits, status, connection lifecycle | `internal/listener/listener.go` | `internal/delivery/delivery.go` defines the record and text/binary detection |
| History, recovery, rotation, clear | `internal/store/store.go` | `internal/app/history.go` and `internal/ui/operations.go` coordinate the clear generation |
| HTTP replay, target URLs, cURL exports | `internal/replay/replay.go`, `curl.go` | Replay and cURL share header policy. Confirmation lives in `internal/ui/review.go` and `app.go` |
| Provider signatures | `internal/sign/sign.go` | The provider registry feeds CLI and TUI choices. Add vectors in `sign_test.go` and coverage in `internal/replay/signing_test.go` |
| Fixture file format, export, CLI replay | `internal/fixture/fixture.go`, `internal/ui/fixture.go`, `cmd/hookline/fixture.go` | The synthetic Razorpay example and receiver test live in `cmd/hookline/testdata` and `cmd/hookline/fixture_test.go` |
| TUI state, event routing, keys | `internal/ui/app.go`, `screen.go`, `msg.go`, `keys.go` | `screen.go` connects the active screen to its input and view behavior. `help.go` renders the key reference. `workspace_test.go` and `interaction_test.go` cover layout and interaction |
| Panes, rendering, previews, filters | `internal/ui/view.go`, `list.go`, `detail.go`, `preview.go` | `format.go` formats timestamps. `internal/style` owns the palette, highlighting, and terminal-safe formatting |
| Editors, diff, and draft review | `internal/ui/body_editor.go`, `editor.go`, `diff.go`, `review.go` | Editor results enter `applyEditorDone` in `app.go`. Check `workspace_test.go` and `replay_confirm_test.go` |
| JSON value copying | `internal/ui/json_pointer.go`, `exports.go` | The pointer selects exact bytes from a complete capture. Exports retain the stale-selection guard. |
| Settings and animation | `internal/ui/settings.go`, `input.go`, `motion.go` | The CLI supplies runtime hooks. `internal/style/theme.go` and `styles.go` define semantic colors and full-frame backgrounds |
| Build, CI, demo, release | `.github/workflows/ci.yml`, `.github/workflows/release.yml`, `.goreleaser.yaml` | Release notes come from `CHANGELOG.md`. The `.vhs` scripts generate `docs/demo.gif`. |

## Data flow and invariants

- The session binds the listener before opening or rotating history. The
  listener snapshots the response status when each request begins and reads
  up to the [documented capture cap](docs/SOURCE.md#limits). It acknowledges the request after the capture hub accepts
  the delivery. The primary sink attempts the JSONL append before queuing
  the live event. Both queues have entry and byte limits. The live budget is
  released on dequeue, including when the UI later ignores a stale event.
  Persistence failures and dropped UI events are tracked separately.
  Opt-in loopback forwarding runs after capture admission and returns a
  bounded downstream response to the caller. See `internal/listener/forward.go`.
- History caps stored bodies and marks partial bodies as truncated.
  JSONL encodes the body as base64. The TUI loads bounded recent history at
  startup and tracks selection by delivery ID. A successful clear
  advances the generation so stale events cannot repopulate cleared history.
  Preserve private history creation on Unix and activate a usable new log
  before pruning existing backups during rotation.
- Bubble Tea v1 serializes UI state in `Update`. Commands perform replay,
  persistence, and expensive preview or diff work and return messages.
  Preserve the identity checks that reject stale results. Use the shared
  workspace geometry for rendering and hit testing. Test resize and
  truncation when adding views. Theme canvas fills cover whole rows.
- Replay preserves request bytes and the captured path and query, applies
  shared header filtering, rejects truncated deliveries, and never follows
  redirects. The session owns its replay engine. Persist only the attempt
  status, duration, time, and generic failure category with the delivery ID.
  Re-sign the outgoing bytes through `internal/sign`. Remote
  confirmation freezes the request, target, and signer for a single send.
  In Diff Review, `s` replays the edited draft or opens destination review.
  Both editors reopen that draft, and the diff baseline remains the capture.
- Fixture version 1 stores the body as a required JSON string. Use
  `"body": ""` for an intentionally empty request. TUI export starts with
  selected metadata and requires human review before writing a new file.
  CLI replay requires an explicit loopback IP and checks the HTTP status.
  Application assertions belong in the test handler or test runner.
- Treat captured bodies, headers, targets, and fixture contents as untrusted
  data. Escape control sequences before rendering. Use synthetic data,
  test secrets, loopback receivers, and isolated `HOOKLINE_DATA_DIR` values
  for new examples and smoke checks.

## Verify a change

```sh
go test ./...
go vet ./...
go test -run '^$' -bench . -benchtime 1x ./...
go build ./cmd/hookline
```

CI runs `go test -race -count=1 -timeout 600s ./...` on Windows, macOS,
and Linux with cgo enabled. The race detector needs a working C compiler.
CI checks `gofmt -l .`, `go mod tidy -diff`, and `golangci-lint run`.
The Linux test job uploads an HTML report as the `go-coverage` artifact.
The vulnerability workflow runs `govulncheck` on changes and weekly.
For a TUI regression, drive `Model.Update` and inspect `View` using the
helpers in `internal/ui/app_test.go`. For terminal-specific input or
rendering, also smoke-test a native terminal session.

Use the [documentation map](docs/README.md) for document ownership, the
[contributor guide](CONTRIBUTING.md) for extension and release work, and
the [README](README.md) for commands and keys, the
[recipes](docs/RECIPES.md) for end-to-end examples, and the
[architecture guide](docs/ARCHITECTURE.md) for design details. The
[workplan](docs/WORKPLAN.md) tracks open work and the
[QA findings](docs/FINDINGS.md) record verification. The original
[spec](SPEC.md), [MVP build report](docs/REPORT.md), and tagged release
notes are historical records.
