# Hookline workplan

Hookline helps developers turn a webhook that broke their handler into a test they can run again. The first users are backend and integration developers who already receive events locally through a provider CLI, a tunnel, or a test sender. The TUI is for exploring real captures. A small command-line replay path can make reviewed fixtures useful in local development and CI.

GitHub is the first distribution channel. Use the pilot to choose the next
investment. Completed work and original release verification evidence are
preserved in the [historical checklist](history/release-checklists.md).
See the [changelog](../CHANGELOG.md) for released and unreleased changes.

## 3. Validate repeat use

- [x] **Prepare a facilitator walkthrough.** The [pilot guide](PILOT.md) covers clean installation, capture, reviewed fixture replay, and a separate forwarding prototype session.
- [x] **Prepare recruitment and evidence collection.** The [pilot guide](PILOT.md#recruitment-and-screening-copy) includes screening questions, an invitation, a session log, follow-up prompts, and the decision criteria.
- [ ] **Recruit five developers with active webhook work.** The public invitation is open. Include developers who already use Stripe CLI, ngrok, or cURL. Done when each participant has a real integration task or a delivery they want to reproduce. [Pilot invitation](https://github.com/DJJW26/hookline/issues/5)
- [ ] **Run a two-week pilot.** Record the participant’s current workflow, install time, time to first capture, time from capture to replay, and where they switch back to another tool. Done when each session has an outcome and a concrete reason for any fallback.
- [ ] **Check for repeat use.** Follow up about a second debugging session or a saved regression test. Done when the results record whether at least three participants reproduced a real issue and at least two reused Hookline or kept a test. Treat the counts as directional evidence.
- [ ] **Choose one follow-up based on the pilot.** Favor fixture replay when users want to retain cases. Favor opt-in capture-and-forward when users repeatedly need traffic to reach their app immediately. If users return to existing tools, investigate their reasons before expanding the scope. Done when the next decision names the evidence behind it.

## 4. Validate the fixture workflow

v0.3.0 includes fixture export and replay. The pilot still
needs to test whether developers use it again.

- [x] **Try the same case with a local coding agent.** The agent reproduced a synthetic Razorpay receiver failure and verified its fix with the same replay command. The trial records the cURL comparison and what the agent could see. [Fixture trial](FINDINGS.md#8-coding-agent-fixture-trial)
- [x] **Add scripted inspection.** `hookline inspect` lists bounded capture metadata in JSON and looks up exact delivery IDs while the TUI is running. [Scripted inspection](SOURCE.md#scripted-inspection)
- [x] **Evaluate MCP against the existing CLI workflow.** Synthetic saved-history inspection and loopback fixture replay cover metadata selection and repeatable sends. Keep the CLI for now; the evaluation defines a bounded read-only MCP interface and the user evidence needed to revisit it. This is a maintainer evaluation, not a user pilot result. [MCP decision](ROADMAP_DECISIONS.md#mcp-evaluation)

## 5. Evaluate live forwarding in the pilot

- [x] **Build and test opt-in local forwarding.** A Windows terminal smoke test captured a binary webhook, forwarded its exact bytes and escaped path to a local receiver, returned the receiver’s response to the caller, and looked up the capture by receipt ID. [Forwarding guide](SOURCE.md#local-forwarding-prototype)
- [x] **Pin forwarding behavior in the session test suite.** The [integration test](../internal/app/session_test.go) verifies binary request and response bytes, escaped paths and queries, downstream status delegation, and the original capture ID after reopening history.
- [ ] **Retest with developers who hit the ingress or forwarding blocker.** Done when those developers can complete the workflow and report whether it replaces their existing setup.

## 6. Revisit distribution after the GitHub release

Use GitHub Release archives for Windows, macOS, and Linux, with
`go install` as the source-based option. Consider Homebrew or Scoop if
pilot users have trouble installing or upgrading by hand. Defer npm
until demand justifies maintaining a platform-specific binary package
alongside the existing Go release.

- [ ] **Review installation friction from the pilot.** Record operating systems, how participants installed Hookline, and where installation failed or required extra setup. Done when there is enough evidence to choose whether an additional channel is worth maintaining.
- [x] **Choose the maintained distribution channels.** Keep GitHub archives for Windows, macOS, and Linux, with `go install` as the source option. Defer npm, Homebrew, and Scoop until concrete installation or upgrade friction warrants their maintenance. Published-channel checks and the audience/benefit comparison are recorded; pilot installation evidence is still outstanding. [Distribution decision](ROADMAP_DECISIONS.md#distribution-decision)
- [ ] **Follow through on WinGet community publication.** The existing pull request now targets v0.4.0. The published x64 and Arm64 ZIPs passed local manifest validation. Upstream validation and moderator approval are pending. Verify package installation and upgrades after it appears in WinGet. [WinGet submission](https://github.com/microsoft/winget-pkgs/pull/497192)
- [ ] **Verify the Terminal Trove listing.** Terminal Trove acknowledged receipt of the submission on 2026-12-04. Check that the public directory lists Hookline and points to the maintained release. [Terminal Trove directory](https://terminaltrove.com/list/)

## 7. Verify the next GitHub release

- [x] **Smoke-test a local release snapshot.** GoReleaser built the six Windows, macOS, and Linux archives. All 12 archive and SBOM checksums matched, and the extracted Windows executable passed its version and read-only inspection checks. [Verification record](FINDINGS.md#10-local-release-snapshot)
- [x] **Exercise shipped commands in the native archive smoke test.** The release workflow runs read-only inspection and exact fixture replay on each native runner, including an expected-status mismatch. [Smoke harness](../scripts/release_smoke.py)
- [x] **Rehearse the Windows upgrade from v0.3.0.** The candidate reopened the released build's history and saved target and replayed the original path, headers, and body. [Upgrade verification](FINDINGS.md#12-release-and-cli-follow-up)
- [x] **Run the Windows race suite on the candidate.** The full suite passed with cgo enabled using an isolated compiler. [Race verification](FINDINGS.md#12-release-and-cli-follow-up)
- [x] **Prepare the next-release documentation cutover.** The proposed v0.4.0 checklist identifies the public README and changelog edits that belong in the release commit. [Release candidate](RELEASE_CANDIDATE.md)
- [x] **Enforce the release compiler and vulnerability gate in Actions.** Setup selects the `go.mod` toolchain before disabling auto-switching. Tag publication depends on the reusable vulnerability scan. [Release workflow](../.github/workflows/release.yml)
- [x] **Clear the reachable Go vulnerability findings.** The release compiler is Go 1.27.5. Windows and Linux-target scans found zero reachable vulnerabilities, and the Go 1.24.0 compatibility suite passed. [Verification record](FINDINGS.md#13-v040-release-blocker-rehearsal)
- [x] **Rehearse the non-snapshot tagged build.** An isolated local v0.4.0 tag produced all six archives, SBOMs, checksums, and dated release notes. [Verification record](FINDINGS.md#13-v040-release-blocker-rehearsal)
- [x] **Smoke-test the packaged Linux binary.** The Linux amd64 candidate passed archive verification, version, help, read-only inspection, and exact loopback fixture replay in a Linux container. [Verification record](FINDINGS.md#13-v040-release-blocker-rehearsal)
- [x] **Verify the v0.4.0 tagged build in GitHub Actions.** Native smoke and CI passed on Windows, macOS, and Linux. The published asset digests matched the attested checksum manifest. Windows archive and versioned Go installs passed the CLI smoke tests. [Tagged workflow](https://github.com/DJJW26/hookline/actions/runs/48862971006) · [GitHub release](https://github.com/DJJW26/hookline/releases/tag/v0.4.0)

## 8. Close architecture audit follow-ups

- [x] **Reconcile audit findings with the current checkout.** The [audit status](AUDIT_STATUS.md) maps each finding to source and regression evidence and records the conditional follow-ups.
- [x] **Render large edited-header diffs outside the UI update loop.** The [regression test](../internal/ui/header_editor_test.go) covers the loading state, replay gating, and stale results after resize.
- [x] **Identify failed duplicates in fixture replay.** The command reports the duplicate's position and stops sending subsequent copies. [Fixture retry guide](SOURCE.md#fixture-retries-and-duplicate-deliveries)
- [x] **Report limited inspection when archive bounds exclude older files.** Scripts can tell when an empty or partial result leaves older history unchecked. [Inspection guide](SOURCE.md#scripted-inspection)
