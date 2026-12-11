# v0.4.0 release candidate

This checklist uses `v0.4.0` as the candidate version. The latest tag is
`v0.3.0`. Keep the README scoped to that version until the candidate's
release commit is ready. [Current README](../README.md)

## Release sequence

1. Review the candidate changes and run available local tests. Check the
   hosted PR checks when the candidate branch is available.
2. Move the reviewed `Unreleased` entries into the dated version section
   of the changelog. Verify the release-note extractor resolves local links.
3. Update the public README for v0.4.0 as specified below. Keep the released
   limits table scoped to v0.4.0 and update any command examples to match the
   tagged binary.
4. Build the snapshot archives and verify checksums, SBOMs, and version
   output. Smoke-test on available native platforms and review the extracted
   release notes.
5. Commit the release docs and code, then create and push the `v0.4.0` tag.
   The tag workflow requires CI, native smoke tests, and the vulnerability
   scan before attesting archives and publishing the release.
6. Verify the GitHub release assets and notes, then check installation and
   version output from the published archives and Go install path.

## README changes required before tagging

- **Install.** Change
  the release scope and source-install command/checkout from `v0.3.0` to
  `v0.4.0`. Keep the source minimum at Go 1.24.0 and confirm the official release
  compiler from the `go.mod` toolchain directive (currently Go 1.27.5).
  Describe the verified Windows/macOS/Linux archive names,
  SHA-256 checksums, SPDX SBOMs, and attestations only after validating the
  produced assets.
- **Features.** Add scripted metadata inspection (`hookline inspect`), exact
  JSON value copy by JSON Pointer, filtered batch replay, outgoing header
  editing, fixture retry and duplicate-delivery simulation, and optional
  loopback forwarding. Describe layered configuration, session diagnostics,
  and older-history paging where they help users understand the new behavior.
- **Commands and keys.** Document `hookline inspect --limit/--id` and the
  fixture replay retry/duplicate flags. Add `--forward`, `--debug`,
  `--stored-body-bytes`, and `--history-bytes` to the flags table, and include
  configuration environment variables or link to their source guide. Add the
  `b`, `J`, `H`, `F`, and `Ctrl+R` interactions to the key reference and
  explain their review and confirmation steps. Update defaults and limits
  from the source guide. [Current defaults and limits](SOURCE.md#limits)

## Scope and links

For source behavior and release mechanics, see the source guide, contributor
guide, and release workflow. [Source guide](SOURCE.md) · [Contributor guide](../CONTRIBUTING.md) · [Release workflow](../.github/workflows/release.yml)
