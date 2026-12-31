# Changelog

Changes are grouped by release, following [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).
Earlier releases retain their [GitHub release history](https://github.com/DJJW26/hookline/releases).

## [Unreleased]

### Added

- Dedicated [privacy policy](PRIVACY.md) covering local capture storage,
  retention and deletion, backup rotation, diagnostics, secret handling,
  clipboard and fixture exports, and outbound replay and forwarding.

### Changed

- Updated the Charm terminal libraries and `golang.org/x/sys`. Source builds
  now require Go 1.24.2 or later.

## [v0.4.0] - 2026-12-12

### Added

- Read-only capture metadata and delivery-ID lookup through `hookline inspect`.
- Exact JSON value copying from the TUI using JSON Pointer.
- Filtered batch replay with destination review and per-delivery outcomes.
- Header editing in the external editor with changes shown in Diff Review.
- Opt-in fixture retry and duplicate delivery simulation for idempotency tests.
- An opt-in loopback forwarding prototype for local webhook handlers,
  enabled with `--forward`.
- Layered `config.json`, environment, and flag settings; saved runtime
  preferences, plus `--stored-body-bytes` and `--history-bytes` limits.
  See the [source configuration guide](docs/SOURCE.md#configuration).
- A session API, bounded capture hub, session-owned replay engine, and
  background-safe history pagination with the `b` key.
- Replay attempt metadata restored after restart, versioned history records,
  and byte-preserving header storage.
- Session diagnostic logs with an optional `--debug` mode.
- Security policy, contributor guide, templates, documentation map, and
  offline Markdown link and anchor checks.

### Changed

- Replay connects directly to the reviewed target, preserves response bytes,
  and supports cancellation with `Esc` in the workspace.
- History enforces one owner per data directory, rotates automatically,
  and tightens generated backup permissions on Unix.
- Shared descriptors drive keys, inspector tabs, body renderers, and providers.
- TUI screens own their key and mouse routing, rendering, footer hints, and
  inspector preview behavior within the shared workspace.
- CI includes fuzzing, vulnerability checks, dependency updates, and release
  archive SBOMs and attestations. Source builds support Go 1.24.0 or later.
- Future release notes are extracted from this changelog; existing release
  notes and QA records remain preserved as historical evidence.

### Fixed

- Fixture replay errors identify which duplicate delivery failed.
- Scripted inspection reports an incomplete scan when older archives
  exceed the scan limit and the requested results could be in those files.

### Security

- Release binaries use Go 1.27.5. Tagged releases require a passing Go
  vulnerability scan before attestation and publication.

## [v0.3.0] - 2026-12-04

### Added

- Reviewed fixture export (`w`) and loopback-only CLI fixture replay.
- Inline body editing (`e`), external editing (`E`), reusable drafts, and
  responsive terminal workspace layouts.
- Runtime settings for target, theme, capture status, signer, and motion.
- Capture admission and live-queue limits, listener timeouts, and visible
  non-loopback listener exposure.

### Fixed

- Draft review and replay handling, missing fixture body validation, and
  history rotation and Unix active-log permission handling.

The [original release notes](docs/releases/v0.3.0.md) retain detailed release
evidence.

## [v0.2.0] - 2026-11-28

### Added

- Razorpay and Cashfree Payment Gateway replay signing.

### Fixed

- Rotation and listener shutdown reliability, invalid replay target handling,
  draft retention after failed sends, bounded deep-JSON previews, and quoted
  Windows editor paths. See the [original notes](docs/releases/v0.2.0.md).

## [v0.1.4] - 2026-11-27

### Released

- Verified GitHub archive and Go install distribution with GitHub, Shopify,
  and Stripe signing. This entry summarizes the verified release rather than
  reconstructing every change from earlier tags. The historical checklist
  remains in the current documentation tree.
