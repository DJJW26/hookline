# How hookline works

This document describes the current source checkout. For the compact
repository map and verification commands, see `AGENTS.md` at the
repository root. Numeric defaults are maintained in the
[source limits table](SOURCE.md#limits); the README describes v0.3.0.

## The one rule

The CLI opens a session and connects it to the terminal UI.
`internal/app` owns the listener, capture queue, history, and settings.
Other in-repository front ends can use the same session without loading
the terminal packages. `internal/ui` uses
`style`, `delivery`, `replay`, `sign`, and `fixture`. The listener, store, and replay
packages share the `delivery.Delivery` record. Replay calls `sign` when a
provider is configured. The core packages can be tested without a terminal.

## Packages

| Package | Responsibility | Notes |
|---|---|---|
| `internal/app` | Session lifecycle and operations | Owns startup, capture events, replay, history, saved targets, and shutdown. |
| `internal/delivery` | The shared `Delivery` record + body-kind sniffing | The contract type; bodies are `[]byte` (base64 in JSON) so binary round-trips |
| `internal/listener` | HTTP capture server | Bounded capture bodies. Admitted captures get an `X-Hookline-ID` and either the configured status or an opt-in loopback forwarding response. |
| `internal/store` | JSONL persistence | Flushes appended lines, skips torn records on load, caps saved bodies, and rotates the active log. |
| `internal/replay` | Replay jobs and cURL export | The engine bounds concurrent requests and queued jobs. Both paths filter transport-owned and connection-specific headers. |
| `internal/httprequest` | Shared HTTP request rules | Replay and forwarding share base URL validation, captured path and query construction, and header filtering. |
| `internal/sign` | Provider descriptors and replay signatures | Each descriptor owns its signature headers and the metadata eligible for fixture export. |
| `internal/fixture` | Versioned regression fixtures | Builds a draft from a complete text capture, keeps selected metadata headers, and validates fixture files independently of history. |
| `internal/style` | Theme roles, borders, glyphs, and highlighting | Theme registry (`dark`/`light`/`mono`) and `Styles` sheet. Wrapping combines word wrap and hard wrap. |
| `internal/ui` | The Bubble Tea app | Elm-architecture model; owns layout, keys, modes |
| `cmd/hookline` | CLI entry points | Validates flags, opens a session, and adapts its operations to the TUI. `fixture replay` runs without the TUI or history store. |

## Data flow of one webhook

1. `app.Open` binds the listener before opening history. It starts the
   bounded capture hub in `internal/capture` before serving requests.
2. The listener sets header, request read, response write, and idle
   timeouts. It admits a bounded number of concurrent requests. Additional requests receive HTTP 503
   with `Retry-After: 1` and are skipped before capture. An admitted
   handler reads up to the body cap plus one byte to
   detect truncation, copies the headers and incoming Host, assigns an ID,
   and builds a `Delivery`. Once the hub admits it, the handler returns the
   configured capture response or forwards to the [loopback target](SOURCE.md#local-forwarding-prototype)
   and returns its bounded response. The hub checks both pending capture count and queued request bytes. If admission fails, the handler returns HTTP 503
   with `Retry-After: 1`. A body read error attempts HTTP 400.
3. The serial primary sink attempts `store.Append`, then pushes the delivery and save
   outcome into a bounded channel without blocking for the UI. Queued
   body backing arrays also have a combined byte budget. If either
   limit is hit, the callback counts a dropped live update. The status
   bar reports dropped updates separately from failed saves. The HTTP
   response confirms receipt. Optional sinks have independent, bounded
   queues and report drops or failures through the hub. History clear
   enters the primary queue as a barrier between accepted deliveries.
4. The UI's `waitForDelivery` command waits for the first event and drains
   up to 32 captures into an ordered batch, releasing queue budget for
   each dequeue. `Update` prepends the captures
   to keep the newest first, tracks unread and unsaved deliveries, and re-arms the
   pump. A successful history clear advances the capture generation. The
   UI applies that generation once, even when its first capture arrives
   before the clear result, and ignores older queued captures.
5. `View` renders the frame. Detail content is cached by delivery, tab,
   width, and replay state. The JSON Body preview is capped and
   uses compact JSON when indentation would exceed the cap. The binary
   Body preview displays a bounded prefix. Larger Body and Raw previews use
   a single background worker and discard results for stale preview keys
   or themes.

## The UI model

`internal/ui` is one Bubble Tea model (`Model` in `app.go`) plus small
sub-models. Bubble Tea serializes messages through `Update`. Replay,
history clearing, target persistence, and fixture saves return their
results to the model as messages from commands.

- **Workspace** pairs a delivery stream with an inspector. Search, target
  editing, help, settings, and confirmations use one active overlay.
  Edited drafts remain available in the inspector while other actions
  take focus.
- **Focus** travels between the delivery stream and inspector with Tab.
  Keys `1` to `4` directly open Body, Headers, Raw, and Response.
- **Key bindings** live in the ordered action table in `internal/ui/keys.go`.
  Each action declares where it applies. Dispatch, help, and footer hints
  use those bindings, and the tests check for collisions within a scope.
- **Screens** register scoped input, rendering, footer, and lifecycle behavior
  in `internal/ui/screen.go`. The shared model retains capture selection,
  edited drafts, workspace geometry, and command results across screens.
- **Live history limits** (`app.go`). The UI bounds retained delivery count
  and request body bytes. Older deliveries remain in JSONL history.
- **Selection is by delivery ID, not index** (`list.go`): a burst of new
  deliveries shifts every index, but never yanks the selection.
- **Layout** (`view.go`) uses a shared pane geometry for rendering and
  mouse hit testing. At 100 columns and 12 rows it splits horizontally.
  At narrower sizes with at least 64 columns and 18 rows, panes stack.
  Smaller terminals show the focused pane, down to 32 × 8.
- **Timestamps are date-aware** (`format.go` `dayTime`): today renders
  `15:04:05`, this week `Mon 15:04`, older `Jan 02 15:04` — the row math
  measures the rendered width, since it varies by age.
- **Replay results**: a session owns one engine with bounded active and waiting
  job slots. The TUI starts one job at a time and applies a deadline
  including queue time. Esc in the workspace cancels the
  in-flight job. The most recent response body is cached in memory for
  a bounded number of deliveries. The Response tab shows bounded recent attempts
  per delivery, including restored metadata after restart or paging.
- **Footer** separates activity and notices from contextual key hints.
  The activity spinner and scroll marker advance at up to 12 ticks per
  second while active. Reduced motion shows static indicators.
- **Mouse** moves through the pane under the pointer. In the inline
  editor, the wheel moves the caret and the viewport follows. Click
  targets use the same geometry as rendering.

### The edit-and-resend loop

`e` opens text in a Bubbles textarea. Ctrl+S submits the changed body
for review. `E` writes the body to a temporary file and suspends the TUI
with `tea.Exec` while the first available editor runs from `EDITOR`,
`VISUAL`, or the platform default (`notepad` on Windows, `vi` elsewhere).
The edited file comes back as an `editorDoneMsg`; if it
differs, the app opens a colored line diff in the inspector. Press `s`
to prepare a send or Esc to return to inspection with the draft intact.
Press `d` to return to review or `D`, then `y` to discard it. In
Diff Review, `e` and `E` reopen the draft and `r` and `R` are blocked.
Cancelling keeps the previous draft. The latest revision is always
compared with the captured body. Non-loopback sends
require uppercase `Y`. A transport error keeps the draft available for retry.
The original delivery's Response tab shows the latest replay result.
The engine connects directly to the reviewed target and preserves response
bytes. It uses explicit connection timeouts and stops at the first response
on redirects.
HTTP replay and cURL export share URL and header preparation. A remote
approval consumes the prepared request shown in the TUI. Provider
timestamps are generated when the engine sends the request.

### Runtime settings

The settings overlay shows the active target, palette, capture status,
signer, and motion preference. Changes save the corresponding non-secret
preferences to `config.json`; launch-only overrides remain session-local.
See the [configuration contract](SOURCE.md#configuration) for precedence. The listener loads the status once at the start of each
request and uses that same value for its response and capture record.
Replay commands take a snapshot of their target and signer. A target,
provider, or secret change invalidates an unconfirmed remote send.

## The theme system

`internal/style/theme.go` holds a registry of `Theme` values — semantic
color roles (Base/Dim/Faint, Accent/Accent2, Good/Warn/Bad, borders,
surfaces, per-method colors, JSON token colors). `style.New(theme)`
compiles a theme into a `Styles` sheet of ready `lipgloss.Style` values;
the UI receives the sheet and never touches raw colors. Adding a theme =
registering one struct; future config-file themes plug into the same
`Register` call.

Auto uses Lip Gloss adaptive color pairs. Explicit Dark and Light use
fixed palettes, and Mono uses emphasis and textual cues for selection,
read state, and response status. A palette preview refreshes rendered
content while preserving the selected delivery and scroll position.

## Terminal blending

hookline deliberately uses the terminal's own customization surfaces
instead of fighting them:

- **Canvas and panel surfaces** apply the active palette across the frame,
  including blank cells. Nested styled text restores the enclosing
  background after terminal style resets.
- **Dark/light auto-detection** (`--theme auto`) follows the renderer's
  terminal background detection.
- **Color degradation** through Lip Gloss/termenv: truecolor → 256 →
  16 → mono, with `NO_COLOR` and `CLICOLOR_FORCE` respected. The
  `mono` theme degrades to weight-only hierarchy for minimal terminals.
- **OSC 52 clipboard** — the terminal performs the copy when allowed,
  including over SSH. Setting `HOOKLINE_CLIP_CMD` selects an external
  clipboard command.
- **OSC 0/2 window title** set on start (`hookline — 127.0.0.1:4040`).
- **Alternate screen and mouse cell-motion** use terminal escape sequences.
  The interface uses standard UTF-8 glyphs (◆ ⏺ • · …).
- **Responsive layout** recomputes pane geometry on Bubble Tea window-size
  messages. The frame fits the reported width and height.

## Persistence format

One JSON object per line in `hookline.jsonl` (bodies base64 via
`encoding/json`'s native `[]byte` handling):

```jsonl
{"v":1,"type":"capture","id":"1792864078120-b13cd17867ae","ts":"2026-10-24T23:17:58.12+05:30","method":"POST","path":"/e2e/hook","query":"src=test","headers":{"Content-Type":["application/json"],"Host":["127.0.0.1:4040"]},"body_b64":"eyJldmVudCI6InBheW1lbnQuc3VjY2VlZGVkIn0=","src_ip":"127.0.0.1","response_status":200}
```

Appends flush the Go buffer per line. The store holds an exclusive
data-directory lease until it closes. `LoadLast(n)` reads backward in
fixed-size chunks, skipping corrupt or torn lines. Startup reads a bounded suffix of
active history and loads recent records. The `b` key loads
pages of older deliveries across active history and retained
backups. Pagination uses file identity and offsets from the startup
snapshot. Clear invalidates that snapshot.
`Clear` truncates the active log through a separate write
handle to support Windows append-mode rules. `--fresh` renames the active
log after binding the port. The name uses
`hookline-YYYYMMDD-HHMMSS.jsonl` with a sequence suffix for repeated
rotations in the same second. The store also rotates automatically before
the active log exceeds its configured byte limit. Hookline creates the replacement active
log before pruning generated backups to the configured retention count
(see the source limits table). If replacement fails after the rename, the error
identifies the backup containing the previous active history.
On Unix, new history directories and files use `0700` and `0600`,
respectively. Opening history tightens group and other permissions on the
active file and generated backups. Existing directory modes are retained.
Capture records carry `v: 1` and `type: "capture"`. Replay records carry
`v: 1`, `type: "replay"`, and a delivery ID, completion time, HTTP status
and timing or a general failure category. Only the live session retains
the replay destination and response body. Unversioned captures remain
readable. The reader skips unknown record types for supported
versions and reports unsupported versions explicitly. The optional
`headers_b64_v1` field preserves header bytes that JSON strings cannot
round-trip.
The optional `truncated` flag marks partial bodies, and `force_query`
preserves a bare query delimiter. The replay target, when set, is stored
separately in `config.json` and can be cleared from the target prompt.

Version 1 fixture files use an independent JSON object with `version`,
`method`, `path`, and a required string `body`. Optional fields preserve
the raw query, a bare query delimiter, and selected headers. The decoder
rejects invalid HTTP header names or values and a missing or null body.
An empty string explicitly encodes zero
body bytes. Saving creates a new file after review and preserves existing
files. See the [fixture recipe](RECIPES.md#webhook-regression-fixtures)
for the loopback replay command.

## Testing strategy

- **Core packages**: table-driven tests against `httptest` servers and
  temp dirs — a 200-request concurrent burst plus a 500-request burst
  fired in waves of 50, byte-identical replay assertions, corrupt-tail
  reads, truncation caps.
- **UI**: model-level tests (`internal/ui/app_test.go`) drive `Update`
  with real messages and assert on `View` output — same reducer, same
  renderer as production, no terminal required, fully deterministic.
  The layout invariants (width fit, exact frame height) are asserted at
  every layout mode.
- **Style**: highlighting, wrapping and truncation are tested with a
  forced truecolor profile; the mono theme is tested for zero color.
- **Race detector**: `go test -race` is the CI's job (needs cgo, not
  present on every dev box); the design keeps the UI single-goroutine
  (Bubble Tea serializes `Update`) and the store mutex-protected.
- **Fuzzing**: parser targets exercise terminal escaping and wrapping,
  fixture JSON, replay formatting, editor arguments, body previews, form
  decoding, and history reads. Pull requests run short fuzz jobs, and a
  weekly workflow runs them longer.

## Extension points

- **New theme**: add a `Theme` value + `Register` call in
  `internal/style/theme.go`. Nothing else changes.
- **New detail tab**: add one entry to `detailTabs` with labels, a
  renderer, and a predicate for previews that need background work.
  Tab order drives numeric shortcuts and navigation.
- **New body presentation**: add a `bodyRenderers` entry with its label,
  external editor suffix, and renderer. Extend classification and its
  precedence tests in `internal/delivery` when a new body kind is needed.
- **New signer**: add a descriptor in `internal/sign/sign.go` with its
  signature headers and the metadata eligible for fixture drafts. The
  signer receives the final method, URL, filtered headers, body, and
  signing time. Add a fixed signature vector and a replay test.
- **New core consumer**: use `app.Open` to reuse capture admission,
  history, events, and shutdown. Use `listener.Start` for standalone HTTP
  capture with a caller-owned sink.

## Scope

The UI uses Bubble Tea v1, with program setup in the CLI. Hookline starts
one listener per process. The fixture replay command supports local
regression tests. The source build includes opt-in loopback forwarding
for evaluation in the pilot. [Forwarding guide](SOURCE.md#local-forwarding-prototype) · [Workplan](WORKPLAN.md)
