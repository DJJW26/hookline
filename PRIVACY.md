# Privacy Policy for Hookline

**Effective date:** 2026-12-31  
**Applies to:** Hookline (`hookline` / `hookline.exe`) CLI and terminal UI distributed by DJJW26 (including v0.4.0 and subsequent releases via GitHub Releases, Go module installs, and Windows Package Manager).

Hookline is a local-first webhook capture, inspection, and replay tool. It does not require an account, does not collect telemetry or analytics, does not check for updates automatically, and does not transmit any data to DJJW26 or third parties on its own. All captured webhook traffic, settings, and diagnostic logs stay on your machine unless you explicitly replay, forward, copy, or export them.

## 1. Capture and local storage

When you run Hookline, it binds a local HTTP listener (default `127.0.0.1:4040`) and stores files in a single local data directory:

- **Windows:** `%LOCALAPPDATA%\hookline` (falling back to `%USERPROFILE%\AppData\Local\hookline`)
- **macOS and Linux:** `$XDG_DATA_HOME/hookline` (falling back to `~/.local/share/hookline`)
- **Custom override:** the directory set in `HOOKLINE_DATA_DIR`

Hookline writes the following local files inside the data directory:

- **Active capture history (`hookline.jsonl`):** One JSON record per line for each captured request (`type: "capture"`) and replay attempt (`type: "replay"`).
  - Captured deliveries record the generated delivery ID, receipt timestamp, HTTP method, path, query string (and bare-query flag), HTTP headers (plus base64-encoded raw header bytes in `headers_b64_v1` when headers contain non-UTF-8 bytes), base64-encoded request body (`body_b64`), client source IP (`src_ip`), response status, truncation flag, and forwarding flag.
  - Incoming webhook requests can contain personal information, authentication credentials, tokens, cookies, API keys, webhook signatures, or other sensitive payloads sent by the caller. Hookline stores the captured headers, path, query, and body as received up to the configured size limits.
  - Hookline reads up to 10 MiB per incoming request body and stores up to 2 MiB per body by default (configurable from 1 byte to 4 MiB with `--stored-body-bytes` or `HOOKLINE_STORED_BODY_BYTES`). Larger bodies are truncated and marked `truncated: true`.
  - Replay attempt records written to `hookline.jsonl` store only the delivery ID, completion timestamp, duration, HTTP status code, and a generic failure category (`failed`, `canceled`, or `timed out`). Replay target URLs and replay response bodies (up to 16 KiB per response, cached for up to 64 deliveries) stay in process memory for the active session and are not written to `hookline.jsonl`.
- **Saved preferences (`config.json`):** Stores non-secret local preferences (`bind`, `port`, `status`, `target`, `theme`, `sign` provider name, `reduce_motion`, and `limits`). Replay target base URLs configured with `--target` or the TUI are stored in plain text in `config.json`. Do not include credentials in replay target URLs.
- **Session lock (`hookline.lock`):** Enforces exclusive single-session ownership of the data directory. It contains no captured data.
- **Session diagnostics (`hookline.log`):** Stores bounded operational events for the current session (see [Diagnostics](#4-diagnostics)).

In addition, when you open a body (`E`), outgoing headers (`H`), or a fixture draft (`w`) in an external editor (`$EDITOR`, `$VISUAL`, `notepad` on Windows, or `vi` elsewhere), Hookline writes the draft to a temporary file (`hookline-*`) in your operating system's temporary directory and deletes that file when the editor exits. If Hookline or your computer stops unexpectedly, this file may remain and should be deleted manually. Your editor may also keep its own backups or history.

**Storage security:** History, backups, configuration, and diagnostic files are stored as plain-text local files and are not encrypted at rest by Hookline. On Unix systems, Hookline creates the data directory with mode `0700` and creates history, backup, lock, and diagnostic files with mode `0600` (and tightens permissions on existing active history and generated backups when opened). On Windows, access relies on standard per-user NTFS permissions under `%LOCALAPPDATA%`. Because the capture listener is unauthenticated, bind only to loopback (`127.0.0.1`) or an explicitly trusted route.

**Read-only CLI inspection:** Running `hookline inspect` reads local history files without opening a listener, modifying files, or making network calls. Its JSON output includes delivery IDs, timestamps, methods, paths, response statuses, and truncation/forwarding flags, and omits query strings, source IPs, headers, and bodies (note that captured URL paths themselves may contain identifiers).

## 2. Retention and deletion

Hookline retains captured requests and saved preferences locally until you clear them, they are pruned by backup rotation, or you delete the files yourself.

- **Clearing active history in the TUI:** Pressing `x` and confirming truncates the active `hookline.jsonl` file in place and invalidates in-flight UI events so cleared records do not reappear. Clearing with `x` truncates only the active `hookline.jsonl` file; previously rotated backup archives remain on disk until pruned by subsequent rotations or deleted manually.
- **Clearing the saved replay target:** Submit an empty target in the TUI (`t`) or pass `--target ""` to clear the saved `target` from `config.json`.
- **Complete local deletion:** Stop any running Hookline session and delete the entire data directory (`%LOCALAPPDATA%\hookline` on Windows, `$XDG_DATA_HOME/hookline` or `~/.local/share/hookline` on macOS/Linux, or your `HOOKLINE_DATA_DIR`), along with any regression fixture JSON files you saved outside the data directory. If `HOOKLINE_DATA_DIR` points to a directory you also use for other files, delete only `hookline.jsonl`, `hookline-*.jsonl`, `config.json`, `hookline.log`, and `hookline.lock`.
- **Uninstalling Hookline:** Removing the binary or uninstalling the package (including via `winget uninstall`) does not automatically delete the local data directory. Delete that directory manually if you want to remove all stored captures, backups, logs, and settings.

## 3. Backup rotation

Active capture history (`hookline.jsonl`) rotates into a timestamped backup file (`hookline-YYYYMMDD-HHMMSS.jsonl`, with a numeric suffix on same-second collisions) in the same data directory when:

- Appending a record would exceed the active history size limit (default 64 MiB; configurable from 16 MiB to 256 MiB via `--history-bytes` or `HOOKLINE_HISTORY_BYTES`), or
- You start Hookline with `--fresh`.

Hookline creates the new active `hookline.jsonl` file before pruning old backups and retains at most **five** generated backup files per data directory. Older generated backups beyond the five-file limit are deleted automatically.

Rotated backups contain the same captured fields (including headers and base64-encoded bodies) as `hookline.jsonl` and remain accessible through older-history paging (`b`) and `hookline inspect` until pruned or manually deleted.

## 4. Diagnostics

Hookline writes local JSON diagnostic events to `hookline.log` inside the data directory:

- The file is truncated on every session startup and capped at 1 MiB per session.
- By default, Hookline logs only warning-level operational event names (such as `settings_read_failed`, `history_append_failed`, `history_clear_failed`, `history_rotation_failed`, `history_read_failed`, `replay_history_append_failed`, and `http_server_diagnostic`).
- When `--debug` or `HOOKLINE_DEBUG=1` is enabled, Hookline also logs session start and saved-delivery byte sizes and response status codes (`bytes`, `status`).
- Diagnostic logs explicitly exclude request bodies, headers, query strings, replay targets, and signing secrets.
- Diagnostic logs are never uploaded or transmitted automatically.

## 5. Secret handling

- **Webhook signing secrets:** Secrets used for provider re-signing (`--sign` with `cashfree`, `github`, `razorpay`, `shopify`, or `stripe`) are provided only through the `HOOKLINE_SIGN_SECRET` environment variable or a masked interactive prompt inside the TUI settings overlay (`g`).
- **No persistence of signing secrets:** Signing secrets remain in process memory for the current session only. They are never written to `config.json`, `hookline.jsonl`, rotated backups, `hookline.log`, cURL exports, or regression fixtures. Only the selected provider name (for example, `"stripe"`) may be saved in `config.json`.
- **Captured credentials:** Because Hookline records raw incoming HTTP requests, any credentials, bearer tokens, cookies, API keys, or sensitive customer data present in captured headers, queries, or bodies are stored in `hookline.jsonl` and rotated backups as received. Use synthetic payloads and test secrets whenever possible, and review captures before replaying or exporting them.

## 6. Clipboard and export behavior

Hookline writes to your clipboard or exports files only when you explicitly invoke an export action:

- **Body copy (`y`):** Copies the available captured body text to the clipboard.
- **cURL copy (`c`):** Copies a POSIX-shell `curl` command targeting your configured base URL for a complete text delivery (exports are capped at 16 MiB). cURL exports strip hop-by-hop and forwarding metadata headers but retain remaining captured application headers and the request body, which may contain credentials or sensitive data. cURL exports never include `HOOKLINE_SIGN_SECRET` or compute a fresh signature.
- **JSON Pointer copy (`J`):** Copies the exact original JSON bytes for the selected pointer from a complete JSON capture.
- **Clipboard transport:** By default, Hookline uses terminal OSC 52 escape sequences so your terminal emulator updates the clipboard directly (including over SSH when your terminal allows OSC 52). If `HOOKLINE_CLIP_CMD` is set, Hookline pipes the exported text to that local command's standard input instead. Clipboard history, clipboard sync, or remote terminals may retain or transmit copied data outside Hookline's control.
- **Regression fixture export (`w`):** Builds a version 1 JSON draft from a complete text capture (up to 2 MiB) using an allowlist of metadata headers (`Content-Type`, `X-Webhook-Version`, `X-Idempotency-Key`, and non-secret provider event headers such as `X-GitHub-Event`, `X-GitHub-Delivery`, `X-Razorpay-Event-Id`, `X-Shopify-Topic`, and `X-Shopify-Webhook-Id`) rather than copying all captured headers. Hookline opens the draft in your external editor for review and redaction before saving to a new file path you choose (created exclusively without overwriting existing files, mode `0600` on Unix). Request bodies and query strings are included in the draft and must be reviewed before saving or committing to source control.

## 7. Outbound replay and forwarding

Hookline performs no outbound network requests unless you explicitly initiate a replay or opt into forwarding:

- **TUI replay (`r`, `R`, Diff Review `s`, and filtered batch replay `Ctrl+R`):**
  - Sends complete captures (or your edited body/header draft) directly to the HTTP or HTTPS base URL you configured, appending the captured path and query. Truncated captures cannot be replayed.
  - Connects directly without applying environment HTTP proxy settings and never follows HTTP redirects (`3xx`).
  - Strips hop-by-hop, transport-owned, and proxy/client-IP forwarding headers (`Host`, `Connection`, `Forwarded`, `Via`, `X-Forwarded-*`, `Proxy-*`, and similar headers), while transmitting remaining captured application headers (or edited headers) and request body bytes to the chosen target.
  - Requires explicit review and confirmation with uppercase `Y` showing the destination URL(s) and request details before every non-loopback replay and before every batch replay (batches are bounded to 32 complete captures and 8 MiB of bodies).
  - When re-signing is enabled, Hookline replaces the selected provider's signature header(s) with freshly computed signatures over the outgoing request bytes. If signing fails, Hookline aborts the send rather than sending an unsigned request.
- **CLI fixture replay (`hookline fixture replay`):**
  - Sends reviewed fixture requests only to an explicit literal loopback IP address (for example, `http://127.0.0.1:3000` or `http://[::1]:3000`), with optional retries (`--retry-attempts`) and duplicate deliveries (`--duplicate-deliveries`).
- **Opt-in loopback forwarding (`--forward URL`):**
  - Disabled by default. When enabled, accepts only an explicit literal loopback IP address without URL credentials and on a different port than Hookline's listener.
  - Admits the capture locally first, then forwards complete requests directly (no proxy, no redirects, loop protection via `X-Hookline-Forwarded: 1`, 5-second timeout, up to 4 concurrent sends) and returns the downstream status and response body (up to 1 MiB, plus `Content-Type`, `Content-Encoding`, and `X-Hookline-ID`) to the original caller. Downstream responses from forwarding are not saved on disk.

## 8. Telemetry, third parties, and updates

- Hookline does not collect usage telemetry, crash reports, analytics, or advertising identifiers.
- Hookline does not transmit data to DJJW26 or any third-party service unless you explicitly direct a replay or export to that destination.
- Updates to this privacy policy are published at this path in the public repository and recorded in its commit history.

## 9. Contact

- For privacy questions about Hookline, open an issue at [github.com/DJJW26/hookline/issues](https://github.com/DJJW26/hookline/issues) (do not include captured payloads, personal data, or live secrets in public issues).
- To report a security or privacy vulnerability privately, follow [SECURITY.md](SECURITY.md) and [Hookline's Security page](https://github.com/DJJW26/hookline/security).
- For technical limits and configuration details, see [README.md](README.md) and [docs/SOURCE.md](docs/SOURCE.md).
