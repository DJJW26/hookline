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
  round-trip the body through `$EDITOR` with a diff review, then send (`e`).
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
- **Persistent** — history survives restarts as JSONL on disk
  (`--fresh` archives the active log and retains up to five generated
  backups). The listener’s HTTP status acknowledges receipt.
  Check the TUI for save failures. A `!` beside a live delivery marks a
  failed save, and the status bar counts save failures separately from
  dropped live updates.
- **Blend in** — transparent backgrounds, auto dark/light detection,
  truecolor with graceful degradation to 256/16/mono, `NO_COLOR` respected,
  window title set on start. Your terminal's theme shows through, not ours.

## Install

Download the archive for your operating system and architecture from
[GitHub Releases](https://github.com/DJJW26/hookline/releases/latest).
Extract it and run `hookline --version` (`.\hookline.exe --version` in
PowerShell). The release includes a SHA-256 checksum file.

Razorpay and Cashfree Payment Gateway signing require `v0.2.0` or newer.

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
- [Capture and replay GitHub webhooks through an existing tunnel](docs/RECIPES.md#github-webhook-over-a-tunnel).

## Keys

| Key | Action | Key | Action |
|---|---|---|---|
| `j k` / `↑ ↓` | select / scroll | `r` `R` | replay selected / latest |
| `PgUp/PgDn` | page (or ctrl+u/d) | `e` | edit body & resend |
| `n` | next unread | `c` / `y` | copy as cURL / copy body |
| `tab` | switch pane | `t` | set replay target |
| `enter` | inspect delivery | `f` | filter by method |
| `1-4` `h l` | detail tabs | `x` | clear history (confirm) |
| `/` | search (incl. headers) | `?` | help |
| `g` `G` | top / bottom | `q` | quit |

Mouse works too: click to select, wheel to scroll.

## Themes

`--theme auto` (default) follows your terminal's light/dark background.
Also available: `dark` (Dusk — purple accents on your terminal's own
canvas), `light` (Linen), `mono` (Graphite — zero color, weight-only
hierarchy). The palette lives in `internal/style/theme.go`; themes are
registry entries, so adding one is a single struct.

## Flags & data

    --port 4040        listen port            --status 200   final reply status (200–599)
    --bind 127.0.0.1   listen address         --target URL   default replay target
    --theme auto       dark|light|mono|auto   --fresh        rotate history aside
    --sign P           re-sign replays: cashfree|github|razorpay|shopify|stripe
    --version

History is JSONL in `%LOCALAPPDATA%\hookline` on Windows or
`$XDG_DATA_HOME/hookline` on macOS and Linux, with a fallback to
`~/.local/share/hookline` when `XDG_DATA_HOME` is unset. Override the directory
with `HOOKLINE_DATA_DIR`. History contains captured headers and bodies.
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

## Status

See [the workplan](docs/WORKPLAN.md) for release work and pilot goals, and
[the architecture](docs/ARCHITECTURE.md) for how Hookline works.

Tagged builds are packaged with GoReleaser. The demo uses only localhost
and a test payload. On macOS or Linux with VHS, Go, and Python 3 installed,
run `vhs .vhs/demo.tape` from the repository root to record it.

MIT licensed. Built with [Bubble Tea](https://github.com/charmbracelet/bubbletea)
and [Lip Gloss](https://github.com/charmbracelet/lipgloss).
