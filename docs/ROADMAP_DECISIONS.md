# Roadmap decisions

Maintainers evaluated the current checkout with synthetic data on 2026-12-11.
The developer pilot still needs participants and evidence about installation
friction, repeat use, and demand for forwarding.

## MCP evaluation

**Keep the CLI as the agent interface for now.** The concrete
workflow is to find a recent capture by metadata, let a person review and
save its fixture, then ask a coding agent to reproduce a receiver failure
and verify the fix with that fixture. The existing commands cover the
machine-readable selection and repeatable send steps. No participant has
demonstrated an additional workflow that warrants an MCP server.

The current checkout adds `hookline inspect`. Fixture replay is in v0.3.0. See the
[source guide](SOURCE.md#scripted-inspection) and the earlier
[synthetic coding-agent fixture trial](FINDINGS.md#8-coding-agent-fixture-trial).

### Local check

Built the current checkout with Go 1.27.4 on Windows amd64 into a temporary
directory. Set `HOOKLINE_DATA_DIR` to a separate temporary history
directory. Seeded one synthetic JSONL capture (`mcp-eval-001`) using the
body and path from
[`razorpay-payment-captured.json`](../cmd/hookline/testdata/razorpay-payment-captured.json).
Its query and Authorization header contained synthetic private markers.
This tests saved-history inspection, not live capture or TUI export.

| Check | Observed result |
|---|---|
| `hookline inspect --limit 1` | Exit 0; version 1 JSON with the one capture and `scan_limited: false`. |
| `hookline inspect --id mcp-eval-001` | Exit 0; the same exact ID, timestamp, method, path, response status, and truncation flag. |
| Inspection boundary | No query, headers, body, source IP, or private markers in either response. |
| History integrity | SHA-256 of the history file unchanged after inspection and fixture replay. |
| Fixture replay to an explicit `127.0.0.1` receiver returning 422 | Exit 1: `fixture returned HTTP 422, expected 204`. |
| Same fixture and command, receiver returning 204 | Exit 0: `fixture replay matched HTTP 204`. |
| Receiver assertions | Two requests total; both matched the fixture's exact body bytes and `/webhooks/razorpay` path. |

The replay command was:

```sh
hookline fixture replay --file cmd/hookline/testdata/razorpay-payment-captured.json \
  --target http://127.0.0.1:PORT --expect-status 204
```

The receiver bound an ephemeral loopback port. Its response status changed
between runs; no application bug was diagnosed or fixed in this check.
The fixture and source code remain the agent's inputs for diagnosis;
inspection intentionally cannot retrieve full payloads. No network
destination other than the temporary loopback receiver received fixture data.

### What MCP would add, and when to revisit

MCP provides tool discovery and schema-based invocation; the
[protocol's tool interface](https://modelcontextprotocol.io/specification/2025-11-25/server/tools)
would avoid shell command construction in clients that already support it.
That is a potential integration benefit, not evidence of a better debugging
outcome. A server would also require client configuration, protocol
maintenance, packaging, and another access boundary for private captures.
It would not remove fixture review or the need for receiver assertions.

If a developer can name a client/workflow where shell access or command
discovery blocks this sequence, compare that client using the CLI with a
small local stdio prototype. The first prototype should expose only
`list_captures(limit)` and `get_capture_metadata(id)` over the same bounded
store inspection implementation. Fix its data directory at server startup;
do not accept arbitrary filesystem paths from tool arguments. Preserve the
1–200 list bound, exact-ID lookup, `scan_limited`, and the metadata-only
output. Treat returned paths as untrusted data. Exclude body/header/query
retrieval, replay, export, deletion, and network listening from this first
interface. Measure setup steps, task completion, and failures against the
same CLI case before adding a maintained server.

## Distribution decision

**Maintain GitHub Release archives for all three operating systems and
`go install` for developers who already use Go.** This
serves backend/integration developers on Windows, macOS, and Linux with
the same release pipeline and executable. It avoids adding a runtime or
package manager solely to obtain this standalone Go program. It keeps one
versioned artifact set and one release process to verify. The pilot will
test how much friction manual PATH setup and upgrades introduce.

### Published-channel check

On 2026-12-11, the
[GitHub latest-release API](https://api.github.com/repos/DJJW26/hookline/releases/latest)
returned v0.3.0, published 2026-12-04, with `checksums.txt` and amd64/arm64
archives for Windows (`.zip`), macOS, and Linux (`.tar.gz`). The
[release page](https://github.com/DJJW26/hookline/releases/tag/v0.3.0)
documents archive installation and the source-based command. This check
verified publication metadata, not a fresh install on every platform.

The unscoped npm names are occupied by other projects:
[`hookline`](https://registry.npmjs.org/hookline) describes an iohook-based
package, while [`hookline-cli`](https://registry.npmjs.org/hookline-cli)
points to `kaanxsrd/Hookline`. Neither is this repository. The candidate
[`@djjw26/hookline`](https://registry.npmjs.org/@djjw26%2fhookline)
returned 404; this is a lookup, not proof of namespace ownership or a
reserved package name. Do not recommend `npm install hookline` or
`npm install hookline-cli` for this project.

The [Homebrew formula lookup](https://formulae.brew.sh/api/formula/hookline.json)
and the GitHub contents lookups for `bucket/hookline.json` in
[Scoop Main](https://api.github.com/repos/ScoopInstaller/Main/contents/bucket/hookline.json)
and [Scoop Extras](https://api.github.com/repos/ScoopInstaller/Extras/contents/bucket/hookline.json)
returned 404. This checks those exact official entries; it does not rule
out unrelated names or third-party taps/buckets. The current release
configuration contains no npm, Homebrew, or Scoop publication step.

### Alternatives and maintenance

| Channel | Audience and coverage | Cost and decision |
|---|---|---|
| GitHub archives | Windows, macOS, Linux; amd64 and arm64 | Already published. Retain checksums, release version checks, and platform instructions; users manage PATH and replacement. |
| `go install` | Developers with a compatible Go toolchain on supported systems | Existing source option. Keep version-pinned instructions; do not require non-Go users to install Go. |
| npm | Developers already using Node/npm on all three systems | Requires a distinct package identity, launcher, platform selection, synchronized versions, and install/upgrade checks. Defer until users specifically benefit from npm. |
| Homebrew tap | Existing Homebrew users on macOS/Linux | Adds formula updates and install/upgrade checks; does not cover native Windows. Prefer a project tap as the first experiment if this audience reports friction; do not assume acceptance into core. |
| Scoop bucket | Existing Scoop users on Windows | Can reuse release ZIPs but adds version/hash manifests and upgrade checks. Revisit if Windows users ask for managed installation. |

The platform mechanisms are documented by
[npm's package metadata reference](https://docs.npmjs.com/files/package.json/)
(`bin`, OS/CPU selection, optional dependencies),
[Homebrew's installation guide](https://docs.brew.sh/Installation),
[tap documentation](https://docs.brew.sh/Taps), and
[Scoop's app manifest guide](https://github.com/ScoopInstaller/Scoop/wiki/App-Manifests).
Homebrew core has separate
[acceptance requirements](https://docs.brew.sh/Acceptable-Formulae).
These mechanisms make additional packaging possible; they do not establish
Hookline user demand.

Reopen the choice when pilot notes identify a concrete failed installation
or repeated upgrade/PATH friction and name the participant's existing
package manager. Choose the smallest channel that addresses those cases,
then validate install, upgrade, architecture selection, checksum, and
reported version before publishing. No new package channel was selected
or published by this evaluation.

### Terminal Trove

Terminal Trove helps users discover terminal tools. Its [submission page](https://terminaltrove.com/submit/)
prefers standalone binaries and cross-platform tools and requires a preview
and a duplicate-listing check. Its
[alphabetical list](https://terminaltrove.com/list/) had no `hookline`
match on the evaluation date. Use this repository's GitHub release and
demo when preparing a submission, and verify the list again before sending.
Terminal Trove acknowledged receipt of Hookline's submission on
2026-12-04. Public listing verification is still open.
[Workplan](WORKPLAN.md#6-revisit-distribution-after-the-github-release)
