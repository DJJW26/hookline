# ◆ hookline

A local-first webhook inspector that lives in your terminal. Run one
binary, point webhooks at it, and watch deliveries land in a fast,
keyboard-driven TUI — inspect pretty JSON, replay to your dev server, edit
payloads and resend, or copy a text delivery as a cURL command. Hookline
stores captures locally and sends outbound requests when you replay or enable
optional loopback forwarding.

![Hookline captures a test webhook, reviews an edited amount, and displays the replay response](docs/demo.gif)

## Why

Debugging webhooks means answering "what exactly did they send me?" while
providers retry and payloads scroll past in server logs. Web-based tools
(webhook.site, RequestBin) make you paste payloads into a browser; SaaS CLIs
want an account. hookline is none of that: offline, no signup, one static
binary, and it blends into whatever terminal you already customized.

This guide describes **v0.4.0**. See the [changelog](CHANGELOG.md) for release
changes and the [source guide](docs/SOURCE.md) for configuration and detailed
behavior.

## Features

- **Capture HTTP webhooks** — inspect methods, paths, headers, JSON, forms,
  and binary bodies. See the [limits table](#capture-limits) for capture and storage caps. When the live queue fills, the
  status bar counts skipped UI updates separately from save failures.
- **Inspect fast** — syntax-highlighted JSON, aligned headers, raw bytes,
  auto-response; unread markers for new arrivals; live search (`/`, matches
  headers too) and method filter (`f`).
- **Replay & edit** — resend a complete delivery to a target (`r`),
  edit the body in the terminal with `e`, or open it in your configured
  editor with `E` (Notepad by default on Windows). Both open a diff before replay.
  The target's answer lands in the response tab; toasts are colored by
  status class.
  Edit outgoing headers with `H`, or review a batch of filtered captures
  with `Ctrl+R` before sending them one at a time.
  Each non-loopback replay shows the destination and request
  for confirmation with uppercase `Y`. The target persists to `config.json`
  between runs.
- **Signature re-signing** — re-sign Stripe, GitHub, Shopify, Razorpay,
  and Cashfree Payment Gateway webhooks, including edited replays. Set
  `--sign` and `HOOKLINE_SIGN_SECRET` to enable signing.
- **Export** — copy a complete text delivery as a POSIX-shell cURL command (`c`)
  or copy the available body (`y`). Replay requires a complete capture
  and supports binary bodies and HEAD requests with bodies. Clipboard
  support over SSH depends on the terminal allowing OSC 52. cURL exports
  contain captured application headers and can include credentials. Use
  direct replay to generate a fresh provider signature.
- **Exact JSON values** — use `J` and a JSON Pointer to copy a value with its
  original JSON bytes, including string quotes and escapes.
- **Regression fixtures** — review and save a complete text capture as a
  versioned file, then replay it against a local test handler from the CLI.
  Simulate provider retries and duplicate deliveries to test idempotency.
- **Scripted inspection** — read saved capture metadata as JSON with
  `hookline inspect`, including while a capture session is running.
- **Loopback forwarding** — opt in with `--forward` to capture requests and
  return a local handler's response to the original caller.
- **Persistent** — history survives restarts as JSONL on disk
  (`--fresh` archives the active log and retains up to five generated
  backups). Press `b` to load older captures from active history and backups.
  History also rotates automatically at its configured size. The listener’s
  HTTP status acknowledges receipt when forwarding is disabled.
  Check the TUI for save failures. A `!` beside a live delivery marks a
  failed save, and the status bar counts save failures separately from
  dropped live updates.
- **Terminal themes** — adaptive light and dark palettes, a monochrome
  theme, and visible selection and status indicators at lower color depths.

## Install

Hookline is distributed as a standalone Go executable. Download the
archive for your operating system and architecture from
[GitHub Releases](https://github.com/DJJW26/hookline/releases/latest).
For releases with a software bill of materials (`.spdx.json`), use the
[GitHub CLI](https://cli.github.com/) to verify the downloaded archive before
extracting it. Replace `YOUR_ARCHIVE` with the filename and `YOUR_TAG` with
the release tag.

    gh attestation verify YOUR_ARCHIVE --repo DJJW26/hookline --signer-workflow DJJW26/hookline/.github/workflows/release.yml --source-ref refs/tags/YOUR_TAG

The release also includes a SHA-256 checksum file. After extracting the
archive, run `./hookline --version` (`.\hookline.exe --version` in
PowerShell).

On macOS, Gatekeeper may block the downloaded binary. Build Hookline with
`go install` below or
[follow Apple's instructions for opening a verified download](https://support.apple.com/en-us/102445).

Installing `v0.4.0` from source requires Go 1.24.0 or newer. The `go.mod`
toolchain directive selects Go 1.27.5, also used for official release builds;
Go can download that toolchain automatically.

    go install github.com/DJJW26/hookline/cmd/hookline@v0.4.0

The [contributor guide](CONTRIBUTING.md) describes the current checkout
and its build requirements. To build the release from a checkout:

    git clone --branch v0.4.0 https://github.com/DJJW26/hookline.git && cd hookline
    go build -o hookline ./cmd/hookline

On Windows, build with `go build -o hookline.exe ./cmd/hookline` and run
`.\hookline.exe` from the checkout. The recipes use `hookline` for a
binary on your PATH.

## Quickstart

- [Capture and replay a sample locally](docs/RECIPES.md#local-quickstart) with shell and PowerShell commands.
- [Replay an edited Stripe event with signature verification](docs/RECIPES.md#stripe-cli-with-signature-verification).
- [Replay Razorpay and Cashfree Payment Gateway webhooks](docs/RECIPES.md#razorpay-and-cashfree-payment-gateway-replay).
- [Turn a captured webhook into a regression fixture](docs/RECIPES.md#webhook-regression-fixtures).
- [Capture and replay GitHub webhooks through an existing tunnel](docs/RECIPES.md#github-webhook-over-a-tunnel).

Read saved metadata without starting a listener:

    hookline inspect --limit 10
    hookline inspect --id DELIVERY_ID

Inspection defaults to 50 captures and accepts limits from 1 to 200. Its JSON
output includes paths and statuses but excludes queries, source IPs, headers,
and bodies. See [scripted inspection](docs/SOURCE.md#scripted-inspection) for
scan limits.

Replay a reviewed fixture against a loopback receiver with retries and two
extra copies after success:

    hookline fixture replay --file capture.json --target http://127.0.0.1:3000 --expect-status 204 --retry-attempts 3 --retry-delay 100ms --duplicate-deliveries 2

`--retry-attempts` includes the initial send (1–5, default 1). Unexpected
HTTP 408, 429, 5xx, and transport failures can retry with a doubling delay.
`--retry-delay` accepts 1ms–5s (default 100ms). `--duplicate-deliveries` adds
0–4 copies after an expected 2xx response; each must match that status and
is not retried. `--timeout` covers the whole run (default 15s, maximum 1m).
The target requires a literal loopback IP. Use `--sign PROVIDER` with
`HOOKLINE_SIGN_SECRET` to re-sign every send.

## Keys

| Key | Action | Key | Action |
|---|---|---|---|
| `j k` / `↑ ↓` | select / scroll | `r` `R` | replay selected / latest |
| `PgUp/PgDn` | page (or ctrl+u/d) | `e` / `E` | edit in terminal / external editor |
| `n` | next unread | `c` / `y` | copy as cURL / copy body |
| `tab` | switch pane | `t` | set replay target |
| `enter` | inspect delivery | `f` | filter by method |
| `1-4` `h l` | detail tabs | `x` | clear history (confirm) |
| `/` | search (incl. headers) | `?` | help |
| `g` `G` | top / bottom | `q` | quit |
| `,` | runtime settings | `w` | review and save a fixture |
| `d` | reopen the edited draft | `D`, then `y` | discard the draft |
| `b` | load older history | `J` | copy a JSON Pointer value |
| `H` | edit outgoing headers | `Ctrl+R` | review filtered batch replay |
| `F` | cycle method filter | `Esc` | cancel active replay or batch |

Mouse works too: click to select, wheel to scroll.

In the terminal editor, press `Ctrl+S` to review changes or `Esc` to cancel.
From Diff Review, press `e` or `E` to keep editing the current draft.
Press `s` to replay the edited request or review its remote destination.
`r` and `R` are available for captured requests from the workspace.
Use `E` for bodies over 64 KiB or text that needs byte-for-byte formatting
the terminal editor cannot preserve.

`H` opens outgoing headers in the external editor; review the header and body
diff before sending. `Ctrl+R` freezes the loaded captures matching the current
search and method filters for review. Check the destinations and count, then
press uppercase `Y` to send. Batches allow up to 32 complete captures and
8 MiB of bodies; truncated captures are skipped and counted in review.
`f` opens a method picker (Enter applies, Esc cancels), while `F` cycles
methods directly. For `J`, enter a pointer such as `/data/items/0/id`, or
leave it empty for the whole JSON value; copying requires complete JSON.

The layout adapts from side-by-side panes to stacked or single-pane
inspection as the terminal shrinks. The footer shows the active keys.

## Runtime settings

Press `,`, then the setting key to make changes from the TUI.

| Key | Setting | Effect |
|---|---|---|
| `t` | Replay target | Sets or clears the saved target. `t` also opens the prompt directly from the workspace. |
| `h` | Theme | Previews the palette as you move through the choices. Enter applies it for the session, and Esc restores the previous theme. |
| `s` | Capture response | Changes the HTTP status for new requests in the session. In-flight requests keep the status they started with. |
| `g` | Replay signer | Changes or disables re-signing. Selecting a signer prompts for a masked secret that stays in memory for the session. |
| `m` | Reduced motion | Toggles static activity indicators for the session. Set `--reduce-motion` to start with static indicators. |

The settings panel displays the active listener address and port. Use
`--bind` and `--port` at startup to change them.
The header flags binds that listen beyond loopback and shows the bound
address. The listener accepts webhook requests without authentication.

## Themes

`--theme auto` (default) follows your terminal's light/dark background.
Choose `dark` for Dusk, `light` for Linen, or `mono` for Graphite.
The palettes live in `internal/style/theme.go`.

## Flags & data

    --port 4040        listen port            --status 200   final reply status (200–599)
    --bind 127.0.0.1   listen address         --target URL   default replay target
    --theme auto       dark|light|mono|auto   --fresh        rotate history aside
    --sign P           re-sign replays: cashfree|github|razorpay|shopify|stripe
    --reduce-motion    use static activity indicators
    --forward URL      capture and forward to a literal loopback IP
    --debug            write session diagnostic details to hookline.log
    --stored-body-bytes 2097152   saved body cap (1 byte–4 MiB)
    --history-bytes 67108864     active log rotation (16–256 MiB)
    --version

Settings resolve from built-in defaults, saved `config.json`, environment
variables, then explicit flags. Launch overrides apply to the session;
explicit `--target` also saves the target. TUI settings save preferences.
See the [configuration table](docs/SOURCE.md#configuration) for the
`HOOKLINE_*` environment variables. `--debug` or `HOOKLINE_DEBUG=1` adds
capture sizes and statuses to diagnostics, excluding bodies, headers, and
signing secrets. The diagnostic log resets on startup and is capped at 1 MiB.

`--forward http://127.0.0.1:3000` enables the optional forwarding prototype.
Use a different port from Hookline's listener. The original caller receives
the downstream response (up to 1 MiB); Hookline does not save that response.
See [local forwarding](docs/SOURCE.md#local-forwarding-prototype) for its
timeouts, concurrency limits, and error statuses.

History is JSONL in `%LOCALAPPDATA%\hookline` on Windows or
`$XDG_DATA_HOME/hookline` on macOS and Linux, with a fallback to
`~/.local/share/hookline` when `XDG_DATA_HOME` is unset. Override the directory
with `HOOKLINE_DATA_DIR`. History contains captured headers and bodies.
On Unix, Hookline creates private history directories and log files and
tightens permissions on active history and generated backups when it opens.
Only one capture session can use a data directory at a time; use separate
`HOOKLINE_DATA_DIR` values for concurrent sessions.

The replay target lives in `config.json` next to it. Use a base URL such as
`http://localhost:3000/api`. Hookline appends the delivery path and query.
Use HTTP or HTTPS without a query or fragment. In the TUI, submit an empty
target to clear it. With `--sign`, the
signing secret comes from `HOOKLINE_SIGN_SECRET`. For Stripe, use the full
endpoint secret, including the `whsec_` prefix. For `--sign razorpay`, use
the configured Razorpay webhook secret. For `--sign cashfree`, use the
Cashfree Payment Gateway client secret for the receiver's test environment.
Cashfree replays get a fresh timestamp along with the new signature.
Set `HOOKLINE_CLIP_CMD` to use a local clipboard command such as
`clip.exe` or `wl-copy` in place of OSC 52.

### Capture limits

These are the v0.4.0 defaults. Partial captures cannot be replayed or
exported as complete requests. A live update can be skipped while its
history save is still attempted; check save failures separately.

| Resource | v0.4.0 limit or default |
|---|---|
| Captured request body | 10 MiB; larger requests are marked truncated |
| Body saved to history | 2 MiB; larger stored bodies are marked truncated |
| Captures in flight | 64; excess requests receive `503` and `Retry-After: 1` |
| Capture hub awaiting persistence | 64 captures and 64 MiB of request data; same overload response |
| Live UI queue | 1,024 deliveries and 64 MiB of body buffers |
| Startup history | 200 captures; scan at most 64 MiB from the active log |
| Older history | 40 captures per page from active history and retained backups |
| Session history | 2,048 deliveries and 256 MiB of request bodies |
| Active history rotation | 64 MiB; configurable with `--history-bytes` |
| Generated history backups | Five retained |
| Inline editor | 64 KiB; use `E` for larger text bodies |
| HTTP timeouts | Header 5 s; read 30 s; write 45 s; idle 60 s |

See the [source guide](docs/SOURCE.md#limits) for additional limits
and configuration, and the [architecture](docs/ARCHITECTURE.md#data-flow-of-one-webhook)
for the current capture lifecycle.

## Status

If you're actively debugging webhooks, help test Hookline in a two-week
developer pilot. [Pilot invitation](https://github.com/DJJW26/hookline/issues/5)

See [the documentation map](docs/README.md), [contributor guide](CONTRIBUTING.md),
[security policy](SECURITY.md), [privacy policy](PRIVACY.md), and [the workplan](docs/WORKPLAN.md) for release work and pilot goals, and
[the architecture](docs/ARCHITECTURE.md) for how Hookline works.

Tagged builds are packaged with GoReleaser. The demo uses only localhost
and a test payload. On macOS or Linux with VHS, Go, and Python 3 installed,
run `vhs .vhs/demo.tape` from the repository root to record it.

MIT licensed. Built with [Bubble Tea](https://github.com/charmbracelet/bubbletea)
and [Lip Gloss](https://github.com/charmbracelet/lipgloss).
