# Current source guide

This describes the current checkout, including unreleased changes. For
released behavior, read the [release README](../README.md). The
[changelog](../CHANGELOG.md#unreleased) summarizes the differences.

## Configuration

Settings live in `config.json` in the data directory described by the
[README](../README.md#flags--data). Precedence, from lowest to highest, is
built-in defaults, saved configuration, `HOOKLINE_*` environment variables,
then explicitly supplied flags. An omitted flag leaves lower layers intact.

```json
{
  "bind": "127.0.0.1",
  "port": 4040,
  "status": 200,
  "target": "http://127.0.0.1:3000",
  "theme": "auto",
  "sign": "",
  "reduce_motion": false,
  "limits": { "stored_body_bytes": 2097152, "history_bytes": 67108864 }
}
```

| Config key | Environment | Flag |
|---|---|---|
| `bind` | `HOOKLINE_BIND` | `--bind` |
| `port` | `HOOKLINE_PORT` | `--port` |
| `status` | `HOOKLINE_STATUS` | `--status` |
| `target` | `HOOKLINE_TARGET` | `--target` |
| `theme` | `HOOKLINE_THEME` | `--theme` |
| `sign` | `HOOKLINE_SIGN` | `--sign` |
| `reduce_motion` | `HOOKLINE_REDUCE_MOTION` | `--reduce-motion` |
| `limits.stored_body_bytes` | `HOOKLINE_STORED_BODY_BYTES` | `--stored-body-bytes` |
| `limits.history_bytes` | `HOOKLINE_HISTORY_BYTES` | `--history-bytes` |

The two byte settings accept integer bytes. Stored bodies allow 1 byte
through 4 MiB; active history allows 16 through 256 MiB. Launch overrides
apply to the session, except an explicit `--target` also saves the target
(an empty value clears it). The TUI settings overlay saves target, theme,
capture response status, signer selection, and reduced motion. Signing
secrets come from `HOOKLINE_SIGN_SECRET` or a masked session prompt and
are never written to configuration. A saved signer still needs a secret.

`--fresh` and `--version` are CLI actions. `--debug` / `HOOKLINE_DEBUG=1`
enable session diagnostics, not saved settings. Warning and error events
are written to `hookline.log`; debug adds capture sizes and status codes.
Diagnostic events exclude bodies, headers, and signing secrets.

## Limits

These are current source defaults. Byte values use MiB = 1,048,576 bytes.
Some low-level APIs permit callers to override their own budgets; the
CLI exposes only the two storage byte settings above.

| Resource | Default |
|---|---|
| Captured request body | 10 MiB |
| Stored request body | 2 MiB; configurable |
| Captures in flight | 64 |
| Capture hub awaiting persistence | 64 captures and 64 MiB of request data |
| Live UI queue | 1,024 deliveries and 64 MiB of body buffers |
| HTTP timeouts | Header 5 s; read 30 s; write 45 s; idle 60 s |
| Startup history | 200 captures; scan at most 64 MiB from active history |
| Older history page | 40 captures per page |
| Session history | 2,048 deliveries and 256 MiB of request bodies |
| Active history rotation | 64 MiB; configurable |
| Generated backup retention | Five |
| Replay engine | Four active jobs and 32 waiting jobs |
| TUI replay deadline | 15 s, including queue time |
| Replay response cache | Latest response for up to 64 deliveries |
| Replay attempt metadata | Up to 20 attempts per delivery |
| JSON / binary preview | 100 KiB / 4 KiB |
| Inline editor | 64 KiB |
| Diagnostic log | Reset on startup; capped at 1 MiB |

At listener or capture-hub capacity, requests receive HTTP `503` and
`Retry-After: 1`. Receipt follows hub acceptance and is independent of
history-save success. Live-update drops and save failures are counted
separately. Partial bodies remain marked truncated and cannot be replayed.

## History and replay

Only one Hookline process can use a data directory at a time. Use a
different `HOOKLINE_DATA_DIR` for concurrent sessions. Opening history on
Unix tightens permissions on active history and generated backups. The
store rotates automatically and preserves legacy unversioned records.
Press `b` to page through older captures from the active log and retained
backups, within session limits. Clear invalidates the paging snapshot.

Press `f` to choose a captured HTTP method or **All**. Move with the
arrow keys or `j` and `k`, apply with Enter, or cancel with Esc. Press
`F` to cycle methods directly. The method filter works alongside text
search.

Press `J` on a complete JSON capture and enter a JSON Pointer such
as `/data/items/0/id` to copy just that value. Use `~1` for a slash
in a property name and `~0` for a tilde. An empty pointer copies the
whole JSON value. Strings keep their JSON quotes and escapes.

Replay uses a session-owned engine, connects directly to the reviewed
target, preserves response bytes, and never follows redirects. HTTP
replay and cURL export use the same URL and header preparation. They
remove forwarding metadata such as `Forwarded`, `Via`, and
`X-Forwarded-*` before sending to a new target. The capture still shows
the original headers. Press `Esc`
in the workspace to cancel an active replay. Attempts retain status,
duration, completion time, and generic failure category after restart;
response bodies and destinations are session-only. Captured bytes that
JSON strings cannot preserve use a versioned header-byte field on disk.

### Edit outgoing headers

Press `H` on a capture or in Diff Review to edit its outgoing headers in
the same external editor as `E`. Use one `Header-Name: "value"` line per
value. Repeat the name on separate lines for multiple values. The editor
is limited to 512 values and 64 KiB. Review header changes alongside any
body changes before replaying. Replay manages transport headers and
applies its forwarding-header policy.

### Batch replay

Press `Ctrl+R` to review a replay of the loaded captures matching the
current search and method filters. Review the destinations and request
count, then press uppercase `Y` to send. Press Esc to cancel the review
or stop the running batch. Hookline sends one request at a time in the
reviewed order. The batch is limited to 32 complete captures and 8 MiB
of request bodies. The review counts any skipped truncated captures.
Narrow the filters to fit within those limits. The list and Response tab
show outcomes for individual deliveries.

### Fixture retries and duplicate deliveries

```sh
hookline fixture replay --file capture.json --target http://127.0.0.1:3000 \
  --expect-status 204 --retry-attempts 3 --retry-delay 100ms
```

`--retry-attempts` includes the initial send and accepts up to five
attempts. Unexpected HTTP 408, 429, 5xx, and transport failures can trigger
a retry. The delay doubles after each failed attempt. The command's
`--timeout` covers the complete run.

Use `--duplicate-deliveries 2` to send two extra copies after the first
matching 2xx response. This lets a test receiver assert idempotency. Each
copy uses the configured delay and must return the expected status.
If a copy fails, the error identifies its position among the requested
duplicates and the command stops. Retries and duplicates preserve fixture
bytes and re-sign each request when signing is enabled.

## Local forwarding prototype

Run `hookline --forward http://127.0.0.1:3000` to capture webhook
requests and pass them to a handler on the same machine. The target must
use a literal loopback IP and a different port from Hookline's listener.
An optional base path is prepended to the
captured path. Forwarding preserves complete body bytes and the captured
query. The original caller receives the downstream status and body, up
to 1 MiB, with Content-Type, Content-Encoding, and the capture ID.
Forwarding neither follows redirects nor relays a Location header.

Hookline admits the capture before forwarding. A truncated request
receives HTTP 413. The prototype allows four concurrent downstream sends
and returns HTTP 503 when busy. The downstream deadline is five
seconds. Timeouts receive HTTP 504, and other downstream failures or
oversized responses receive HTTP 502. Requests marked with
`X-Hookline-Forwarded: 1` receive HTTP 508 to stop a forwarding loop.

The target controls the capture response in this mode. The Response tab
directs users to the original caller for the forwarded result. Saved
inspection records set `forwarding` to true and leave
`response_status` at zero because downstream responses are not stored.

## Scripted inspection

Use `hookline inspect --limit 10` to list recent saved captures or
`hookline inspect --id DELIVERY_ID` to look up an exact delivery ID. The
command can run while the TUI is listening. It uses the same data directory
and reads saved history without opening a listener or writing to the log.

The version 1 JSON response contains a newest-first `captures` array with
delivery IDs, timestamps, methods, paths, response statuses, and
truncation flags. Paths can contain identifiers. The output excludes
queries, source IPs, headers, and bodies. The default limit is 50 and the
maximum is 200. The scan covers up to 64 MiB across the active log
and the five newest archives. `scan_limited` indicates that the scan
stopped at a byte or archive limit before satisfying the lookup or list
request. Live clear and rotation can affect the snapshot.
