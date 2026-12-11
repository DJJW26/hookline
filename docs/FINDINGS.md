# Hookline QA findings

Outcome of the adversarial-testing campaign over the v0.1 MVP: bugs found
and fixed, improvements shipped, what is left for later. Companion to
`docs/REPORT.md` (v0.1 build) and `docs/ARCHITECTURE.md`.

## 1. Bugs found by the testing campaign & fixed

Each item names the fix site and the test exercising it (the frame
invariants live in `assertFrameFits`, `internal/ui/app_test.go`).

- **gzip/JSON-CT misclassification corrupted cURL exports** — a gzip body
  labeled `application/json` was inlined into the cURL command; binary
  bytes now beat the declared Content-Type in `Delivery.Kind`
  (`internal/delivery/delivery.go`), pinned by the delivery probe
  ("json ct with gzip magic is binary").
- **Replay followed redirects silently** — a 30x chain reported the last
  hop's answer as the target's; the client now stops at the first response
  (`CheckRedirect` → `http.ErrUseLastResponse`,
  `internal/replay/replay.go`), and `TestDoRedirectBehavior` logs a
  FINDING if a redirect is ever followed again.
- **Torn request bodies were persisted** — a client aborting mid-body
  stored a partial payload as if complete; the handler now refuses the
  capture with a 400 instead of recording it
  (`internal/listener/listener.go`), asserted by
  `TestProbeListenerStopWhileRequestInFlight` (want zero captures).
- **Unbreakable-token frame overflow** — wordwrap alone passes 2000-char
  tokens through and blows the frame; wrapping is wordwrap followed by a
  hard wrap (`internal/style/highlight.go`, `Styles.Wrap`), pinned by
  `TestWrapBreaksUnbreakableRuns`.
- **Tiny-terminal frame overflows** — header (`view.go headerLine`),
  status line (`statusLine`), list rows (`renderRow`), the empty-state
  hints (`emptyList`, now truncated to the pane width) and the help
  overlay all overflowed below ~96×24; every band clamps to the terminal
  now (`internal/ui`), pinned by `TestProbeFrameSweepSizes` and
  `TestProbeEmptyStateNarrowOverflow`.
- **Stale scroll offset after filtering** — filtering while scrolled deep
  rendered a blank list; the offset is clamped in the list render
  (`internal/ui/list.go`), pinned by
  `TestFilterAfterDeepScrollDoesNotBlankList`.
- **OSC 52 race** — the clipboard flush could fire before the renderer
  painted the sequence; the flush now waits 80 ms, comfortably past the
  ~60 fps repaint (`internal/ui/msg.go`, `app.go`), pinned by
  `TestCopyEmitsOSC52ViaView`.
- **Search allocation storm** — filtering lowercased every body several
  times per frame; search now runs over per-delivery cached haystacks
  (body capped at 64 KiB) and a cached visible list
  (`internal/ui/app.go`), pinned by `TestSearchMatchesBodyWithinCap` and
  `TestProbeClearThenBurstRebuildsCaches`.
- **esc-in-search hint mismatch** — the status line promised "esc clear"
  but esc only cancelled; esc in the find prompt now lifts the live
  filter, and cancel leaves no text behind in the prompt widget
  (`internal/ui/app.go` `updateInput`), pinned by
  `TestSearchEscClearsFilter` + `TestProbeCtrlUIsClearsLiveSearch`.
- **Mouse events leaked through overlays + X-coordinate hit-testing** —
  clicks/wheels in overlay modes moved the hidden list and split-layout
  hit-testing ignored which pane was clicked; mouse input is gated to
  normal mode and `listRowAt` respects the pane split
  (`internal/ui/app.go`), pinned by `TestMouseIgnoredInOverlayModes` and
  the click-boundary probes.
- **Invalid-UTF-8 cURL corruption** — exporting such bodies via cURL
  replaced bytes with U+FFFD; they are classified binary now
  (`internal/delivery` sniffing, `internal/replay/curl.go`), pinned by
  `TestKindInvalidUTF8IsBinary` and `TestToCurlInvalidUTF8TreatedAsBinary`.
- **Help overlay height overflow** — the single-column help exceeded the
  pane at short heights; rows are trimmed (`fitHelpRows`) and the
  two-column threshold follows the widest row (`internal/ui/help.go`),
  pinned by `TestProbeResizeTransitionsMidMode` +
  `TestProbeHelpTwoColumnThreshold`.
- **Detail pane one row short** — its height math double-counted the
  title row; content is now exactly h-2 rows inside the border
  (`internal/ui/detail.go`), caught by the exact-frame-height invariant
  (`TestNarrowLayoutStacks`).
- **List row off-by-one** — the separator budget counted 2 leading
  columns but rendered 3; the budget is now derived from the rendered
  pieces, measuring the variable-width time column
  (`internal/ui/list.go` `renderRowContent`), pinned by
  `TestProbePathTruncationBoundary`.

## 2. Pragmatic improvements implemented (product review)

- **Replay closes the loop**: the target's response head (≤16 KiB,
  `internal/replay/replay.go`) is shown in the response tab; toasts are
  colored by status class (≥400 bad, ≥300 warn); list rows carry a replay
  status badge (`internal/ui/app.go`, `detail.go`, `list.go`).
- **Replay target persists** to `config.json` in the data dir
  (`Config.TargetSave` wiring in `internal/ui/app.go`,
  `cmd/hookline/main.go`).
- **Non-loopback replay guard**: the original campaign added a replay
  confirmation. The current prompt shows the exact destination and requires
  uppercase `Y`.
- **Date-aware timestamps**: today renders `15:04:05`, this week
  `Mon 15:04`, older `Jan 02 15:04` (`internal/ui/format.go` `dayTime`).
- **Paging & unread flow**: PgUp/PgDn / ctrl+u/d page the list or scroll
  the detail; `n` jumps to the next unread delivery (`internal/ui`).
- **Header search**: `/` matches headers, not just method/URL/body
  (`internal/ui/app.go` `haystack`).
- **Target shown in the status bar** when space permits. Replay notices
  take priority when the row is full (`internal/ui/view.go`).
- **`--fresh` rotates** history to `hookline-<timestamp>.jsonl` (keeps 5)
  instead of destroying it (`cmd/hookline/main.go`,
  `internal/store/store.go` `Rotate`).
- **`http://` auto-prefix** on the target input, so `localhost:3000`
  works (`normalizeTarget`, `internal/ui/app.go`).
- **Signature re-signing on replay** — the P0 from Recommended next,
  shipped after the campaign: `--sign stripe|github|shopify` with
  `HOOKLINE_SIGN_SECRET` re-signs every replay (edited bodies included)
  for the provider's HMAC check (`internal/sign`).

## 3. Follow-ups proposed in the original campaign

See the [workplan](WORKPLAN.md) for the current order of work.

- **P0 — batch replay of the filtered set** with per-row outcomes: the
  "re-send all 40 failed webhooks after I fix the server" workflow needs
  fan-out plus a visible pass/fail per row.
- **P1 — save delivery to file (`w`)** for attaching to bug reports.
- **P1 — load-more history (`--limit`)**: today the session loads a
  bounded window (`LoadLast(200)`); older pages stay on disk.
- **P1 — strip proxy-injected headers on replay** (tunnel/via headers
  from the original capture would poison the resend).
- **P1 — method picker overlay**: the `f` cycle is fine for 5 verbs, weak
  for arbitrary ones.
- **P2 — retry simulation** with Stripe-like backoff (idempotency check).
- **P2 — jq-path copy** and **header editing** before resend.

Environment limits found during testing: `go test -race` is not runnable
here (`-race requires cgo`; no local C compiler) so it belongs in CI; and
the Windows loopback SYN backlog shapes the burst probe — 500 requests
fire in waves of 50 concurrent (500 simultaneously-dialed loopback
connections can trip OS SYN handling; `TestProbeListenerBurst500`).

## 4. Verification

- `gofmt -l .` prints nothing; `go vet ./...` is clean; a full build
  with `-ldflags "-X main.version=0.1.1"` succeeds and `--version`
  prints `hookline 0.1.1`.
- `go test -count=1 -timeout 300s ./...` — all six packages ok: **136
  test functions** (8/17/15/15/16/65); `internal/ui` is 26 behavior
  tests plus 39 adversarial probes. (After the signature re-signing
  batch the suite is 8 packages with 14 more test functions: the
  `internal/sign` table, the replay/UI signing tests and the `--sign`
  flag validation.)
- **End-to-end capture (live, v0.1.1 binary)**: ran `bin/hookline.exe`
  with a throwaway `HOOKLINE_DATA_DIR`, POSTed a JSON webhook with a
  custom header mid-run — auto-response 200, and the JSONL record landed
  with id, timestamp, headers, base64 body, source IP and response
  status; the TUI emitted its altscreen/mouse/title sequences on boot.
- `TestDoRedirectBehavior -v` reports `redirect handling: reported
  status 302` with no FINDING log — the no-redirect fix holds.
- **Probe sweeps across terminal sizes**: `TestProbeFrameSweepSizes`
  renders a full frame at 20×6, 40×10, 60×15, 80×24, 120×30 and 200×60,
  asserting the frame-width/height invariant at each; the mode-matrix and
  mouse-boundary probes sweep every mode transition and pane edge.

## 5. QA before the Razorpay and Cashfree release

This round tested the `v0.1.4` lineage with the pending Razorpay and Cashfree
signers on Windows amd64. Two independent reviewers ran focused probes in
temporary copies or overlays. The checklist after the findings tracks fixes.

### Stress results

- A real Windows TUI captured 1,200 loopback requests in 0.53 seconds with
  24 workers. The TUI showed all 1,200 with zero drops or save failures. Every
  request ID, method, escaped path, query, and body matched the saved JSONL.
- A local HTTP receiver verified 2,048 Razorpay and Cashfree replays across
  32 workers. Captured signatures were replaced once, Cashfree replaced both
  old timestamp values with one fresh value, and the edited decimal and raw
  body bytes survived. The focused signing and replay tests passed 10 repeats.
  The probe used test secrets without live provider accounts.
- All eight packages passed `go test -shuffle=on -count=5 -timeout 300s ./...`.
  `go vet ./...` and `go test -run '^$' -bench . -benchtime 150ms -benchmem ./...`
  passed. The race suite could not build locally because GCC is unavailable.

### Confirmed defects

| Impact | Finding | How to reproduce and what happens |
|---|---|---|
| High | Torn log consumes the next saved delivery | Seed a JSONL file with a valid row followed by a partial row without a newline. `Append` succeeds, but loading the history drops the new row because it joined the damaged line. [Store append](../internal/store/store.go) |
| High | Rapid rotation overwrites a backup | Rotate twice in the same second with a new record between calls. Both rotations succeed at the same path on Windows and the first backup disappears. [Store rotation](../internal/store/store.go) |
| High | Decoded form controls reach terminal output | Open the Body tab for a form value containing a percent-encoded control byte. The default form renderer emits the decoded byte directly. The Raw tab escapes it. Confirmed with a benign BEL byte. [Form renderer](../internal/style/highlight.go) |
| High | Diff can send edits the user cannot review | Change a line below the initial diff viewport. Scroll keys never reveal it, yet the send key still sends the edit. [Diff input](../internal/ui/app.go) · [Diff view](../internal/ui/view.go) |
| High | Replay target query changes the destination path | Replay `/hook?n=1` to a target ending in `/api?tenant=demo`. The receiver gets `/api?tenant=demo/hook?n=1` because the target and captured URL are concatenated directly. [Replay URL construction](../internal/replay/replay.go) |
| Medium | Edited draft disappears when replay validation fails | Edit a delivery and press send with an unset target. The error is shown after the pending draft has been cleared. A missing signing secret takes the same validation path. [Diff submission](../internal/ui/app.go) · [Replay validation](../internal/ui/app.go) |
| Medium | Cleared target comes back after restart | Save an HTTPS target, then submit an empty target. The UI clears it in memory while the saved target remains on disk. [Target input](../internal/ui/app.go) |
| Medium | Startup history stays in memory after clear | Load a 1 MiB saved body and clear history. The displayed items and session-byte count reset, while the model's copy of the startup configuration still references the body. [Model initialization](../internal/ui/app.go) |
| Medium | Empty-body bursts bypass eviction and copy the list repeatedly | Send 10,000 zero-byte capture events to the model. All 10,000 remain, the tracked body size stays at zero, and cumulative allocations reach about 412 MiB on this host. [Eviction and insert](../internal/ui/app.go) |
| Medium | Long values and some small terminals overflow the frame | A 150-character search rendered 240 columns in a terminal 120 columns wide. A long path in diff review rendered 62 columns at width 24. A 2×1 terminal received a 70×4 normal frame. [List title](../internal/ui/list.go) · [Detail title](../internal/ui/detail.go) · [Diff and status](../internal/ui/view.go) |
| Medium | Earlier timer clears a newer error toast | Show a notice, then a second error. Deliver the first notice's expiry message. The new error disappears because expiry has no association with the originating toast. [Toast expiry](../internal/ui/app.go) |
| Medium | Partial response body looks successful | A replay target returns `200` with `Content-Length: 10` and closes after three bytes. Replay returns `200`, the partial body, and a nil error. [Replay response reading](../internal/replay/replay.go) |
| Medium | `OPTIONS *` bypasses capture | Send a server-wide `OPTIONS *` request. Go's HTTP server responds `200` without a Hookline ID and the history stays empty. [HTTP server setup](../internal/listener/listener.go) |
| Medium | Interim status is saved as the response status | Run with `--status 103`. The wire response is `103 Early Hints` followed by `200 OK`, while history shows only `103`. [Status validation](../internal/listener/listener.go) |
| Medium | cURL export can inline binary data past the sniff window | Send 512 ASCII bytes followed by a NUL with a JSON content type. The export includes a NUL that a POSIX argument cannot represent. [Body classification](../internal/delivery/delivery.go) · [cURL export](../internal/replay/curl.go) |
| Medium | cURL normalizes dot segments | Export a capture for `/a/../hook`. Direct replay sends the original path, while the exported command sends `/hook`. [cURL export](../internal/replay/curl.go) |
| Low | Capture omits the incoming `Host` | Send a request with `Host: tenant.example`. The captured headers omit the host because `net/http` exposes it as `Request.Host`. This affects inspection of virtual-host routing. [Capture handler](../internal/listener/listener.go) |
| Low | Capture loses a bare query delimiter | Send `/webhook?`. The delivery renders and replays as `/webhook` because it only records a nonempty query string. [Delivery URL](../internal/delivery/delivery.go) |
| Low | A valid UTF-8 rune split by the sniff window looks binary | Place `é` immediately after 511 ASCII bytes. The 512-byte probe covers one byte of the rune and classifies valid text as binary. [Body classification](../internal/delivery/delivery.go) |
| Low | cURL export suppresses empty header values | Capture an empty `X-Empty` header. Direct replay sends it, while the exported cURL command omits it because the generated syntax tells cURL to suppress the header. [cURL header export](../internal/replay/curl.go) |

### Fixed in the first batch

- [x] Separate an unterminated JSONL line from the next write when opening
  history, preserving complete records that lack a final newline.
- [x] Reserve distinct backup names for same-second rotations and keep
  retention in sequence order.
- [x] Escape decoded controls and malformed UTF-8 in form keys and values.
- [x] Reject query and fragment components on replay base URLs before sending
  or generating a cURL command. The delivery's own path and query still apply.

### Fixed in the second batch

- [x] Scroll the diff review with `j`/`k` or Page Up/Down to see changes below
  the first viewport. Diffs that exceed the review limit cannot be sent.
- [x] Keep the edited draft when replay validation fails. Set or change the
  target with `t` from the diff and return to the same draft.

### Fixed in the third batch

- [x] Persist an empty replay target so a cleared URL stays cleared on restart.
- [x] Report interrupted response-body reads as replay errors and include the
  HTTP status in the error.
- [x] Preserve dot segments in exported cURL requests with `--path-as-is`.
- [x] Preserve explicitly empty header values in exported cURL requests.

### Fixed in the fourth batch

- [x] Release startup history references once the model loads the active
  deliveries. Clearing history also releases the filtered view cache.
- [x] Associate each toast timer with its own notice so earlier timers leave
  newer errors on screen.
- [x] Reject interim HTTP status codes for `--status` so captured history
  reflects the final response sent to the client.
- [x] Allow UTF-8 runes to finish across the body sniff boundary. Malformed
  UTF-8 at the boundary still classifies as binary.

### Fixed in the fifth batch

- [x] Preserve a bare query delimiter through capture, saved history, replay,
  and cURL export. Older history records still load with their original URLs.
- [x] Check the full payload before inlining a cURL body so late NUL bytes
  and malformed UTF-8 are classified as binary for export.

### Fixed in the final batch

- [x] Bound live history by delivery count as well as body bytes. Reuse
  space ahead of the newest-first list so bursts do not allocate a new
  list on every arrival. Older deliveries remain in the JSONL history.
- [x] Fit list, detail, and diff titles to their panes and clamp the final
  frame to the terminal dimensions, including 2×1 terminals.
- [x] Capture `OPTIONS *` in the normal listener. Replay and cURL export
  send the server-wide request target `*` even if the base URL has a path.
- [x] Record the incoming Host with the captured headers. Replay and cURL
  export use the destination URL's authority.

The final Windows stress run sent 10,000 empty-body requests on 24 keep-alive
connections. Hookline saved all 10,000, retained 2,048 in the live view, and
reported 6,006 live updates dropped under queue backpressure. It reported no
save failures. This run also exposed a duplicate `v` in the status-bar version
label for tagged builds. The label now displays a single prefix.

### Follow-up checks

- [x] Escape terminal controls and malformed UTF-8 in every line of the replay
  diff while preserving the original bytes for replay.
- [x] Show an explanation when cURL export encounters a binary body. Replay
  can send the complete binary payload.
- [x] Write replay target configuration through a temporary file and report
  save failures. A failed edit keeps the previous target and the text in the
  prompt. An unsaved `--target` applies for the current session and emits a warning.

## 6. Wide QA pass (2026-11-28)

### Findings from the QA pass

| Impact | Finding | Verified behavior |
|---|---|---|
| High | Rotation can delete a manually named backup | Place `hookline-000-manual-backup.jsonl` alongside the active log and rotate past the retention limit. The retention glob includes and deletes the manual backup. [Backup pruning](../internal/store/store.go) |
| High | JSON previews retain far more memory than the display cap | Inspect 16 valid 2,401-byte JSON bodies, each with 1,200 nested arrays. The preview cache retains about 44 MiB for 37.5 KiB of captured data because the full pretty-printed output is cached before the preview is cut. [JSON preview cache](../internal/ui/detail.go) |
| Medium | Invalid editor settings can crash Hookline or fail to launch | Set `EDITOR` to only spaces and press `e`. Hookline panics. A quoted executable path containing spaces is split into separate tokens, so the executable cannot be located. [Editor launch](../internal/ui/editor.go) |
| Medium | Invalid replay targets are accepted and persisted | Submit `https://` in the target prompt. Hookline saves it as the active target. The same validator accepts unsupported schemes and malformed hosts. An empty export base also produces a cURL command with a relative URL. [Target validation](../internal/replay/replay.go) |
| Medium | Edited draft is lost after a replay network failure | Edit a body, send it to a local target, and report a connection refusal. The UI shows the error after discarding the edited draft, so retrying requires repeating the edit. [Replay submission](../internal/ui/app.go) · [Replay result](../internal/ui/app.go) |
| Medium | Replay forwards connection-specific headers | On a loopback replay, the receiver got a captured `Keep-Alive` header and an ordinary diagnostic header explicitly named by the original `Connection` header. [Replay header filtering](../internal/replay/replay.go) |
| Medium | cURL export sends different headers from direct replay | Against the same loopback receiver, exported cURL sent the original `Connection` and `Accept-Encoding` fields. For a plain body captured without a content type, cURL added `application/x-www-form-urlencoded`. Direct replay omitted all three. [cURL header export](../internal/replay/curl.go) |
| Medium | Exported HEAD requests can hang or time out | Export `HEAD /hook` against a keep-alive target that sends `Content-Length: 18` and no body. The exported command uses `-X HEAD`, which leaves cURL waiting for 18 bytes. Direct replay completes. [cURL method export](../internal/replay/curl.go) |
| Medium | Failed `--fresh` startup still rotates history | Start with existing history and use `--fresh` with an occupied port. Hookline exits with a bind error after moving the active log into an archive. An ordinary retry opens an empty history. [Startup order](../cmd/hookline/main.go) |
| Medium | A fresh idle connection delays quit and causes a shutdown error | Connect a local client socket and quit before the client sends its first request. Hookline waits out its two-second shutdown budget and exits with status 1. The initial burst runs also sometimes timed out when the client kept its connections open. [Shutdown handler](../internal/listener/listener.go) · [CLI shutdown](../cmd/hookline/main.go) |
| Medium | A long replay target can hide error messages | In a 100-column terminal, use a loopback target with an 80-character path and trigger a replay connection refusal. The destination takes nearly the entire status row and the error detail disappears. [Status line](../internal/ui/view.go) |
| Low | Page Down uses the wrong row count in the short layout | At 46×9, the fallback layout displays multiple capture rows. Page Down moves by one row because the navigation calculation still uses the height of the hidden stacked list. [List height](../internal/ui/view.go) · [Fallback layout](../internal/ui/view.go) |

### Verification

- The shuffled suite passed three times across all eight Go packages.
  `go vet`, the native build, and the listener, store, style, and UI benchmarks
  passed. Cross-builds succeeded for Linux and macOS on x64 and ARM64, and for
  Windows ARM64.
- Four 32-worker loopback stress runs sent 1,536 mixed-size requests each.
  The test closed its client's idle connections before stopping Hookline.
  Every receipt ID, body, and bare query delimiter matched after reopening
  history. Each run queued 1,024 live events, counted 512 queue drops, and
  reported zero history write failures.
- The Windows terminal smoke test captured JSON, edited it in a real child
  process, reviewed the diff, and replayed it with Cashfree signing. The local
  receiver independently verified the fresh timestamp and signature over the
  edited bytes.
- Runtime checks ran on Windows. The local race test requires a C compiler
  that is unavailable on this host. Provider signing checks used local
  fixtures and a loopback receiver.

### Fix verification

All 12 findings in this section are fixed. Regression tests cover backup
retention, failed startup, idle shutdown, JSON preview bounds, editor
arguments, replay draft retry, target validation, HTTP header handling,
HEAD export, status messages, and short-layout navigation.

Deep JSON uses a compact preview when indentation would exceed the preview
limit. An edited replay keeps the draft available for retry after a transport
error. cURL uses HEAD response handling for bodyless HEAD requests. Use direct
replay to send a HEAD request with a body.

The post-fix Windows terminal checks verified signed edit and replay with
both Cashfree Payment Gateway and Razorpay, plus a clean exit with a fresh
idle connection still open. The replay signatures were checked by local
receivers using test secrets. Four
additional 32-worker runs saved and reloaded all 1,536 requests per run
while leaving the client's idle connections open through shutdown.

## 7. Post-v0.2.0 source QA

| Issue | Verified fix |
|---|---|
| `r` or `R` in Diff Review could send a captured request | Both keys leave the draft open and show the `s` shortcut. The regression test checks that `s` sends the edited bytes. |
| Missing and null fixture bodies could send an empty request and pass | Fixture replay rejects both before sending. A local receiver test also confirms that an explicit empty string still sends zero bytes. |
| Neither editor could reopen the current draft | `e` and `E` open the current draft from Diff Review. Cancelling preserves the draft, and later edits are compared with the original capture. |
| The wheel did not scroll long inline bodies | Wheel events over editor text move the caret and scroll the viewport. |

The Go test suite and `go vet` passed. The Windows terminal smoke test
reopened the same draft in both editors, verified the edited Cashfree
replay at a local receiver, and scrolled a multiline body in both
directions. The local Windows host lacked a cgo toolchain for the race
detector.

## 8. Coding-agent fixture trial

The agent received a synthetic Razorpay fixture, a local test secret, and
a loopback receiver in a temporary directory. It ran the same signed
`hookline fixture replay --file capture.json --target "$target"
--expect-status 204 --sign razorpay` command before and after its fix.
Only the port changed when the receiver restarted.

| Run | Hookline | Plain cURL against the same receiver code |
|---|---|---|
| Receiver expected the amount in rupees | Exit 1, expected HTTP 204 and got HTTP 422 | HTTP 422 |
| Receiver expected the fixture's amount in paise | Exit 0, HTTP 204 matched | HTTP 204 |

The cURL comparison used a separate body file, explicit request metadata,
a signature computed over the exact body bytes, and an explicit HTTP 204
assertion. Hookline read those inputs from the reviewed fixture and
handled signing and the status assertion in one command.

Hookline printed the expected and actual statuses. The agent also read
the synthetic fixture and receiver code to diagnose the unit mismatch.
The replay output contained no body, headers, or signing secret. The
trial used synthetic data throughout.

## 9. Forwarding and screen routing verification

- A Windows terminal session captured a binary POST, forwarded the exact
  bytes and escaped path and query to a loopback receiver, returned the
  receiver's HTTP 422 and response body, and found the delivery with the
  ID returned to the caller. The inspector identified forwarding as the
  source of the capture response.
- Windows terminal checks exercised external header editing, filtered
  batch approval, scripted inspection during capture, and exact JSON
  Pointer copying after the screen refactor. The mode transition and
  mid-mode resize tests passed.
- Forwarding and replay share HTTP request rules. Existing replay tests
  still exercise real captures, including `OPTIONS *`, a bare query, and
  rejection of partial captures.

## 10. Local release snapshot

On 2026-12-11, GoReleaser built `0.3.0-next` from the current source in a
temporary checkout. It produced amd64 and arm64 archives for Windows,
macOS, and Linux. All 12 checksums matched and the six SPDX 2.3 inventories
contained Go package entries. The extracted Windows amd64 executable
reported `hookline v0.3.0-next` and returned an empty capture list without
creating the configured data directory.

The full Go suite passed on Windows with Go 1.24.0 and Go 1.27.4. Hosted
native smoke tests on macOS and Linux and GitHub artifact attestations
remain part of the next tagged run. The Go race check was deferred in this
run and completed in the [follow-up](#12-release-and-cli-follow-up).

## 11. Pilot rehearsal and follow-up regressions

A Windows rehearsal installed `v0.3.0` with `go install` in a temporary
directory. It captured a synthetic POST, replayed it from the TUI, reviewed
and saved the fixture, and replayed the fixture from the CLI. Both replays
reached the local receiver with matching bytes, path, and query. The CLI
matched HTTP 200. The developer sessions and repeat-use study are open.
[Pilot guide](PILOT.md)

The current source suite exercises binary forwarding through `app.Open`,
including the downstream status and the capture retained after reopening.
It also checks that a large header-only diff waits for the rendering worker
before replay and that a resize discards the stale result.

## 12. Release and CLI follow-up

- The Windows race suite passed on Go 1.27.4 with cgo enabled and shuffled
  test order. The compiler was WinLibs MinGW-w64 GCC 16.2.0, extracted to a
  temporary directory after checking the archive against its GitHub release
  SHA-256. The shell used the temporary compiler without changing machine
  settings. [Compiler release](https://github.com/brechtsanders/winlibs_mingw/releases/tag/16.2.0posix-23.1.3-14.0.0-ucrt-r3)
- The Windows upgrade rehearsal captured a synthetic webhook using v0.3.0,
  then opened the same directory with the source build. The original
  history and configuration bytes were intact on open. Replay used the
  saved target and delivered the exact escaped path, query, test header,
  and body. The attempt appended to the history, and metadata inspection
  still returned the same capture ID without its query or body.
- A fresh GoReleaser snapshot produced six archives with 12 matching
  archive and SBOM checksums. The expanded smoke ran on the extracted
  Windows amd64 executable. It checked read-only inspection, exact fixture
  replay, and a nonzero exit for an unexpected response status.
  [Smoke harness](../scripts/release_smoke.py)
- Targeted tests cover fixture error messages for failed duplicate
  deliveries and incomplete inspection when six retained backups exceed
  the five-archive scan bound. [Fixture tests](../cmd/hookline/fixture_test.go) · [Inspection tests](../internal/store/inspect_test.go)

## 13. v0.4.0 release blocker rehearsal

- A fresh vulnerability scan flagged Go standard-library issues addressed
  by Go 1.27.5. With that toolchain pinned, `govulncheck` found zero
  reachable vulnerabilities for Windows and Linux. The Windows race suite
  and the Go 1.24.0 compatibility suite passed. [Go releases](https://go.dev/dl/#go1.27.5)
- Workflow review found that a job-wide `GOTOOLCHAIN=local` caused the pinned
  `setup-go` action to select the Go 1.24.0 compatibility minimum for
  release builds. The action now reads the release pin before exporting
  `local`. The tagged workflow also requires the vulnerability scan before
  attestation. Actionlint passed. [Release workflow](../.github/workflows/release.yml)
- A disposable v0.4.0 tag exercised the non-snapshot GoReleaser path. All
  six archives reported Go 1.27.5 in their binary build information, all
  12 checksums matched, and the six SPDX inventories contained Go package
  entries. The release-note extractor selected the dated v0.4.0 section
  and correctly rewrote repository-relative links.
- The extracted Windows and Linux amd64 binaries both reported
  `hookline v0.4.0` and passed help, read-only inspection, exact fixture
  replay, and status mismatch checks. The Linux run used a local Linux
  container with loopback only. Hosted macOS execution and GitHub
  attestation remain open. [Smoke harness](../scripts/release_smoke.py)

## 14. Published v0.4.0 verification

The v0.4.0 tag targets `1aca915551aeeb2209d5bb6e8a5a61ac39147e20`.
GitHub Actions passed CI, the vulnerability scan, and native archive smoke
tests on Windows amd64, Linux amd64, and macOS arm64. Attestation and
publication both completed. [Tagged workflow](https://github.com/DJJW26/hookline/actions/runs/48862971006)

The public release lists six archives, six SBOMs, and the checksum manifest.
All 12 public asset digests matched the hosted workflow artifacts and the
published manifest. GitHub CLI verified the manifest's attestation against
the release workflow and v0.4.0 tag. Both the Windows archive and
`go install ...@v0.4.0` passed version, inspection, and fixture replay smoke
checks. [Published release](https://github.com/DJJW26/hookline/releases/tag/v0.4.0)
