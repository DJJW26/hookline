# Architecture audit status

This reconciles the eight findings in the [30 November architecture audit](ARCHITECTURAL_AUDIT.md#findings-and-structural-fixes)
against the current source on 2026-12-11. The original audit records its
own checkout. Release behavior is documented in the [release README](../README.md).

| Finding | Current implementation and regression evidence |
|---|---|
| 1. A late editor can recreate a cleared draft | Editor identity and capture generation guard completed edits. Tests cover late external completion, inline editor invalidation, and failed clear retaining history. [Clear and editor tests](../internal/ui/history_test.go) |
| 2. Capture queue lacks a byte budget | The session owns the capture hub. Entry and byte limits apply before receipt and again on live UI publication. Tests cover slow consumers, clear ordering, and independent persistence failures and UI drops. [Capture hub tests](../internal/capture/hub_test.go) · [Session history tests](../internal/app/history_test.go) |
| 3. Receipt and shutdown lifecycle | The listener acknowledges hub admission, reports abnormal serving errors, and stops acceptance during shutdown. Tests hold the callback while the client receives its receipt and exercise shutdown while an operation still owns history. [Listener lifecycle tests](../internal/listener/lifecycle_test.go) · [Session history tests](../internal/app/history_test.go) |
| 4. Replay preparation and approval are split | The prepared request and shared HTTP rules serve replay and cURL. Redirect tests assert the first response and zero requests to the redirect destination. UI tests cover the reviewed destination and single-use approval. [Replay parity tests](../internal/replay/request_test.go) · [Redirect tests](../internal/replay/edge_test.go) · [Approval tests](../internal/ui/replay_confirm_test.go) |
| 5. Rendering and exports escape the command boundary | Keyed jobs handle costly previews and diff rendering, including large header-only edits. Exports use commands and retain intent checks. External editor reads are bounded. Tests cover resize, theme replacement, lost export intent, and oversize editor output. [Responsiveness tests](../internal/ui/terminal_reliability_test.go) · [Edited-header tests](../internal/ui/header_editor_test.go) |
| 6. Recovery and rotation can hide data loss | Loading distinguishes missing, unreadable, and invalid configuration. Rotation starts a usable active log before pruning. A data-directory lease prevents concurrent writers, and recoverable cleanup failures are reported. [Configuration tests](../internal/config/config_test.go) · [Rotation tests](../internal/store/persistence_test.go) · [Cross-process and recovery tests](../internal/store/reliability_test.go) |
| 7. History format loses header bytes and reads unbounded records | The private history codec reads legacy records and preserves non-UTF-8 header values. Bounded reverse scans handle torn and oversized records. Fixtures validate HTTP headers before writing or replay. [History compatibility and scan tests](../internal/store/reliability_test.go) · [Version and paging tests](../internal/store/page_test.go) · [Fixture validation tests](../internal/fixture/fixture_test.go) |
| 8. UI registration and state ownership drift | Key and inspector descriptors drive navigation and previews. Screen definitions centralize overlay input and rendering. Replay outcomes replace entries individually within a bounded cache. [Binding tests](../internal/ui/keys_test.go) · [Overlay and resize tests](../internal/ui/interaction_test.go) · [Outcome tests](../internal/ui/replay_confirm_test.go) |

The migration guide also proposes more extensive separation of draft state
and a second capture consumer or history backend. The current session
already runs without the TUI in integration tests. Revisit further
separation once a caller needs it. [Headless session test](../internal/app/session_test.go)

The focused checks for capture, configuration, fixtures, listener,
replay, history, and session recovery passed on Windows, as did the
full race suite in a later run. The hosted platform matrix and artifact
attestations are part of the next tagged release.
[Release workplan](WORKPLAN.md#7-verify-the-next-github-release)
