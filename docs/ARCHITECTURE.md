# How hookline works

This document explains the project's structure, data flow, and the
decisions behind them — read it before changing anything.

## The one rule

The CLI wires the listener, store, and UI together. `internal/ui` uses
`style`, `delivery`, `replay`, and `sign`; the listener, store, and replay
packages share the `delivery.Delivery` record. Replay calls `sign` when a
provider is configured. The core packages depend on the Go standard
library and each other, so they can be tested without a terminal.

## Packages

| Package | Responsibility | Notes |
|---|---|---|
| `internal/delivery` | The shared `Delivery` record + body-kind sniffing | The contract type; bodies are `[]byte` (base64 in JSON) so binary round-trips |
| `internal/listener` | HTTP capture server | 10 MiB capture cap. Successful captures get the configured HTTP status and an `X-Hookline-ID` header. |
| `internal/store` | JSONL persistence | Flushes appended lines, skips torn records on load, caps saved bodies at 2 MiB, and rotates the active log. |
| `internal/replay` | Resend + cURL export | Both paths filter transport-owned and connection-specific headers. Direct replay does not follow redirects and reads up to 16 KiB of the target response. |
| `internal/sign` | Recompute replay signatures | Provider implementations sign the outgoing body and return the headers replay replaces. |
| `internal/style` | Every color, border, glyph | Theme registry (`dark`/`light`/`mono`) + `Styles` sheet; UI never builds a raw style; wrapping is wordwrap followed by a hard wrap (`Styles.Wrap`), so unbreakable tokens can never overflow a frame |
| `internal/ui` | The Bubble Tea app | Elm-architecture model; owns layout, keys, modes |
| `cmd/hookline` | Wiring | Validate flags → bind port → prepare history and config → start serving and run the TUI |

## Data flow of one webhook

1. `cmd/hookline` starts the listener with an `OnDelivery` callback.
2. A request arrives. The handler reads up to 10 MiB plus one byte to
   detect truncation, copies the headers and incoming Host, assigns an ID,
   and builds a `Delivery`. It writes the response before invoking the
   callback. A body read error skips capture and attempts an HTTP 400.
3. The callback attempts `store.Append`, then pushes the delivery and save
   outcome into a 1024-slot channel without blocking for the UI. The HTTP
   status acknowledges receipt. The status bar counts failed saves
   separately from live updates dropped when the channel is full.
4. The UI's `waitForDelivery` command — re-armed after each capture event —
   returns a `CaptureEvent`. `Update` prepends the capture to the model
   (newest first), marks it unread or unsaved, and re-arms the pump. A
   successful history clear advances the capture generation, so older
   events still queued for the UI do not restore cleared deliveries.
5. `View` renders the frame. Detail content is cached by delivery, tab,
   width, and replay state. The JSON Body preview is capped at 100 KiB and
   uses compact JSON when indentation would exceed the cap. The binary
   Body preview displays up to 4 KiB.

## The UI model

`internal/ui` is one Bubble Tea model (`Model` in `app.go`) plus small
sub-models. Bubble Tea serializes messages through `Update`. `View` renders
the model and updates its render caches and scroll bounds.

- **Modes** (`msg.go`): `normal`, `search`, `target`, `diff`, `confirm`,
  `replay confirm`, `help`. Input modes handle their own keys.
- **Focus** travels between two panes (`list`, `detail`) with `tab`;
  the focused pane's border brightens (the Crush idiom) and the status
  line's hints change to match.
- **Live history limits** (`app.go`). The UI retains up to 2,048 deliveries
  and 256 MiB of request bodies. Older deliveries remain in JSONL history.
- **Selection is by delivery ID, not index** (`list.go`): a burst of new
  deliveries shifts every index, but never yanks the selection.
- **Layout** (`view.go`): four bands — header (wordmark left, listener
  state right), pane area (side-by-side ≥ 96 columns, stacked below),
  input row (reserved even when hidden, so opening a prompt never jumps
  the frame), status line (hints or a 4-second toast). Two invariants
  hold at every size and are enforced by tests: every line fits the
  terminal width, and the frame is exactly the terminal height.
- **Timestamps are date-aware** (`format.go` `dayTime`): today renders
  `15:04:05`, this week `Mon 15:04`, older `Jan 02 15:04` — the row math
  measures the rendered width, since it varies by age.
- **Replay memory** (`app.go`): the last replay outcome per delivery is
  remembered (map capped at 64 entries) — list rows carry a replay
  status badge in the meta column, and the detail pane's response tab
  shows the target's actual answer (status, latency, target,
  response-body head) instead of only the auto-response. Replay toasts
  are colored by status class (≥400 bad, ≥300 warn, else good).
- **Toasts** replace the status hints and clear via `tea.Tick`.
- **Mouse**: wheel scrolls the focused pane; a click maps a screen row
  back to a delivery via the same layout math the renderer uses.

### The edit-and-resend loop

`e` writes the body to a temp file and suspends the TUI with
`tea.ExecProcess` while the first available editor runs from `EDITOR`,
`VISUAL`, or the platform default (`notepad` on Windows, `vi` elsewhere).
The edited file comes back as an `editorDoneMsg`; if it
differs, the app enters `diff` mode — a theme-colored LCS line diff —
where `s` prepares the replay and `esc` discards. Non-loopback sends
require uppercase `Y`. A transport error returns to the draft for retry.
The original delivery's Response tab shows the latest replay result.

## The theme system

`internal/style/theme.go` holds a registry of `Theme` values — semantic
color roles (Base/Dim/Faint, Accent/Accent2, Good/Warn/Bad, borders,
surfaces, per-method colors, JSON token colors). `style.New(theme)`
compiles a theme into a `Styles` sheet of ready `lipgloss.Style` values;
the UI receives the sheet and never touches raw colors. Adding a theme =
registering one struct; future config-file themes plug into the same
`Register` call.

Palette lineage: the default dark theme (**Dusk**) borrows Crush's
Charmtone Pantera purple (`#6B50FF` family) and its calm text ladder
(`#ECEBF0/#858392/#605F6B`); Claude Code contributes the restraint —
muted status line, minimal chrome, one accent used sparingly.
Unlike Crush, hookline never paints its own background: panels sit
directly on the user's terminal canvas, so your terminal theme, opacity
and wallpaper show through.

## Terminal blending

hookline deliberately uses the terminal's own customization surfaces
instead of fighting them:

- **Transparent backgrounds** everywhere; only selected rows get a
  subtle surface tint.
- **Dark/light auto-detection** (`--theme auto`) queries the terminal
  background and picks Dusk or Linen.
- **Color degradation** through Lip Gloss/termenv: truecolor → 256 →
  16 → mono, with `NO_COLOR` and `CLICOLOR_FORCE` respected. The
  `mono` theme degrades to weight-only hierarchy for minimal terminals.
- **OSC 52 clipboard** — the terminal performs the copy when allowed,
  including over SSH. Setting `HOOKLINE_CLIP_CMD` selects an external
  clipboard command.
- **OSC 0/2 window title** set on start (`hookline — 127.0.0.1:4040`).
- **Alternate screen and mouse cell-motion** use terminal escape sequences.
  The interface uses standard UTF-8 glyphs (◆ ⏺ • · …).
- **Responsive layout** on `SIGWINCH`/resize: panes split at ≥ 96
  columns and stack below; the frame invariants hold at 80×24.

## Persistence format

One JSON object per line in `hookline.jsonl` (bodies base64 via
`encoding/json`'s native `[]byte` handling):

```jsonl
{"id":"1792864078120-b13cd17867ae","ts":"2026-10-24T23:17:58.12+05:30","method":"POST","path":"/e2e/hook","query":"src=test","headers":{"Content-Type":["application/json"],"Host":["127.0.0.1:4040"]},"body_b64":"eyJldmVudCI6InBheW1lbnQuc3VjY2VlZGVkIn0=","src_ip":"127.0.0.1","response_status":200}
```

Appends flush the Go buffer per line. `LoadLast(n)` scans the active file
through a ring buffer and skips corrupt or torn lines. Startup loads up
to 200 records. `Clear` truncates the active log through a separate write
handle to support Windows append-mode rules. `--fresh` renames the active
log after binding the port. The name uses
`hookline-YYYYMMDD-HHMMSS.jsonl` with a sequence suffix for repeated
rotations in the same second. Up to five generated backups are retained.
The optional `truncated` flag marks partial bodies, and `force_query`
preserves a bare query delimiter. The replay target, when set, is stored
separately in `config.json` and can be cleared from the target prompt.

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

## Extension points

- **New theme**: add a `Theme` value + `Register` call in
  `internal/style/theme.go`. Nothing else changes.
- **New detail tab**: add to `detailTabs`, render in
  `detail.renderBody`, wire a key in `keys.go` help table.
- **New signer**: register a provider in `internal/sign/sign.go`. Keep the
  provider-specific signing input and headers there, and add a fixed
  signature vector and a replay test.
- **New core consumer**: use `listener.Start` with an `OnDelivery`
  callback and give the caller its own persistence and output wiring.

## Scope

The UI uses Bubble Tea v1, with program setup in the CLI. Hookline starts
one listener per process. Plans for headless fixture replay and live
forwarding depend on the pilot. [Workplan](WORKPLAN.md)
