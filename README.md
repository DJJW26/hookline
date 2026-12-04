# ◆ hookline

A local-first webhook inspector that lives in your terminal. Run one
binary, point webhooks at it, and watch deliveries land in a fast,
keyboard-driven TUI — inspect pretty JSON, replay to your dev server, edit
payloads and resend, or copy a text delivery as a cURL command. Hookline
stores captures locally and sends outbound requests when you replay.

![Hookline captures a test webhook, reviews an edited amount, and displays the replay response](docs/demo.gif)

## Why

Debugging webhooks means answering "what exactly did they send me?" while
providers retry and payloads scroll past in server logs. Web-based tools
(webhook.site, RequestBin) make you paste payloads into a browser; SaaS CLIs
want an account. hookline is none of that: offline, no signup, one static
binary, and it blends into whatever terminal you already customized.

## Features

- **Capture HTTP webhooks** — inspect methods, paths, headers, JSON, forms,
  and binary bodies. The listener captures up to 10 MiB per body and
  keeps up to 2 MiB per body on disk. When the live queue fills, the
  status bar counts skipped UI updates separately from save failures.
- **Inspect fast** — syntax-highlighted JSON, aligned headers, raw bytes,
  auto-response; unread markers for new arrivals; live search (`/`, matches
  headers too) and method filter (`f`).
- **Replay & edit** — resend a complete delivery to a target (`r`),
  edit the body in the terminal with `e`, or open it in your configured
  editor with `E` (Notepad by default on Windows). Both open a diff before replay.
  The target's answer lands in the response tab; toasts are colored by
  status class. Each non-loopback replay shows the destination and request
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
- **Regression fixtures** — review and save a complete text capture as a
  versioned file, then replay it against a local test handler from the CLI.
- **Persistent** — history survives restarts as JSONL on disk
  (`--fresh` archives the active log and retains up to five generated
  backups). The listener’s HTTP status acknowledges receipt.
  Check the TUI for save failures. A `!` beside a live delivery marks a
  failed save, and the status bar counts save failures separately from
  dropped live updates.
- **Terminal themes** — adaptive light and dark palettes, a monochrome
  theme, and visible selection and status indicators at lower color depths.

## Install

Hookline is distributed as a standalone Go executable. Download the
archive for your operating system and architecture from
[GitHub Releases](https://github.com/DJJW26/hookline/releases/latest).
Extract it and run `hookline --version` (`.\hookline.exe --version` in
PowerShell). The release includes a SHA-256 checksum file.

Razorpay and Cashfree Payment Gateway signing require `v0.2.0` or newer.
Use `v0.3.0` or the current source build for the inline editor, runtime
settings, fixture commands, and capture and history hardening described
below. The external editor opens with `E` in `v0.3.0` and `e` in `v0.2.0`.

To install with Go 1.27.2 or newer:

    go install github.com/DJJW26/hookline/cmd/hookline@latest

Or build from a checkout:

    git clone https://github.com/DJJW26/hookline.git && cd hookline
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

Mouse works too: click to select, wheel to scroll.

In the terminal editor, press `Ctrl+S` to review changes or `Esc` to cancel.
From Diff Review, press `e` or `E` to keep editing the current draft.
Press `s` to replay the edited request or review its remote destination.
`r` and `R` are available for captured requests from the workspace.
Use `E` for bodies over 64 KiB or text that needs byte-for-byte formatting
the terminal editor cannot preserve.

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
    --version

History is JSONL in `%LOCALAPPDATA%\hookline` on Windows or
`$XDG_DATA_HOME/hookline` on macOS and Linux, with a fallback to
`~/.local/share/hookline` when `XDG_DATA_HOME` is unset. Override the directory
with `HOOKLINE_DATA_DIR`. History contains captured headers and bodies.
On Unix, Hookline creates private history directories and log files and
tightens permissions on the active log when it opens.
Backups from earlier versions may still have their old permissions.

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

Hookline allows 64 captures in flight by default. When
the listener is at capacity it returns HTTP `503` with `Retry-After: 1`.
The live UI queue holds up to 1,024 deliveries and 64 MiB of queued body
buffers. When either limit is reached, Hookline still attempts to save
the delivery and counts the skipped live update. The listener uses
5-second header, 30-second read, 45-second write, and 60-second idle
timeouts. See the [capture lifecycle](docs/ARCHITECTURE.md#data-flow-of-one-webhook)
for how those limits are applied.

## Status

See [the workplan](docs/WORKPLAN.md) for release work and pilot goals, and
[the architecture](docs/ARCHITECTURE.md) for how Hookline works.

Tagged builds are packaged with GoReleaser. The demo uses only localhost
and a test payload. On macOS or Linux with VHS, Go, and Python 3 installed,
run `vhs .vhs/demo.tape` from the repository root to record it.

MIT licensed. Built with [Bubble Tea](https://github.com/charmbracelet/bubbletea)
and [Lip Gloss](https://github.com/charmbracelet/lipgloss).
