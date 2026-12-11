# Hookline pilot guide

Use this facilitator guide for the planned developer sessions.
[Workplan](WORKPLAN.md)

## Scope and safety

Use the latest published binary for the clean-install and capture-to-fixture
walkthrough. Record its version in the evidence log. Keep opt-in `--forward`
as a separate retest for participants with a forwarding blocker. It is
available starting with v0.4.0.
[Forwarding guide](SOURCE.md#local-forwarding-prototype)

Recruit people with active webhook work, especially those who already use a
provider CLI, a tunnel, or cURL. Prioritize developers who have hit an
ingress or forwarding blocker for the optional retest. Ask participants to
use synthetic events or a sanitized payload they are authorized to handle.
Never ask for production credentials, customer data, signing secrets, or
unredacted capture files.

Use a fresh temporary Hookline data directory for every session. Captures
contain request headers and bodies. Do not collect the history directory,
screenshots with payloads, or raw fixtures. The facilitator records timings,
task outcomes, sanitized error categories, and participant-approved
observations only. A participant can skip any task or stop at any time.

## Prepare the session

Before the session, confirm the participant has a webhook task they can
describe without sharing sensitive payloads. Ask which OS and terminal they
use, how they currently install Hookline or similar tools, and whether they
normally receive events through a provider CLI, tunnel, or direct test
sender.

Have these ready:

- A clean user account or machine state where Hookline is not already on PATH.
- The latest release archive for the participant’s OS and architecture, or the release
  page so they can find it themselves.
- Go only if they choose `go install`. Use the version required by the release README.
- Python 3 for the documented local receiver, two terminal windows, and a
  third terminal for the synthetic request.
- A timer and a copy of the evidence log below.
- For the optional forwarding retest, v0.4.0 or later, a local test
  receiver, and two free loopback ports. Explain clearly that this checks
  prototype behavior.

Do not coach through a step unless needed for safety or to recover a blocked
session. Record the time and the smallest hint that allowed progress. If the
participant’s normal setup is easier or more representative, let them use it
and note the deviation.

## Clean install to reviewed fixture

Start the timer when the participant begins finding or installing Hookline.
Time install-to-version separately from each later task. Give them the
[README install guide](../README.md#install) and
[local recipes](RECIPES.md#local-quickstart) without a verbal walkthrough.

1. Ask them to locate and install the latest release archive. If they choose
   source install, record that and check the documented Go requirement.
   Have them run `hookline --version` (or `.\hookline.exe --version`
   in PowerShell). Pass when the command runs and reports the selected release version.
2. Ask them to follow the local quickstart to start its standard-library
   Python receiver and Hookline on loopback. Set a unique
   `HOOKLINE_DATA_DIR` before launching. Use these commands in PowerShell.

   ```powershell
   $env:HOOKLINE_DATA_DIR = Join-Path ([IO.Path]::GetTempPath()) ('hookline-pilot-' + [guid]::NewGuid().ToString('N'))
   hookline --bind 127.0.0.1 --port 4041 --target http://127.0.0.1:3000
   ```

   In macOS or Linux, use the recipe’s `mktemp -d` setup and shell
   invocation. Keep the receiver on `127.0.0.1:3000` and Hookline on
   `127.0.0.1:4041`.
3. In the third terminal, send the recipe’s synthetic JSON request to
   `http://127.0.0.1:4041/hooks/demo?source=local`. Ask the participant to
   find it in Hookline and inspect the method, path, query, and body. Record
   first-capture time and any fallback. Pass when the request is visible,
   its path and query are `/hooks/demo?source=local`, and its content matches
   the synthetic input.
4. Ask them to replay the captured request to the local receiver, then find
   the receiver’s response in Hookline. Pass when the receiver gets the
   expected path and body and Hookline shows its response.
5. Ask them to export a fixture with `w` and review the draft. Save it as
   `pilot-synthetic.json` in the scratch working directory. Create the
   directory first if they choose a subdirectory. Confirm the `path` is
   `/hooks/demo`, the `query` is `source=local`, and the body is the
   complete synthetic input. Check that headers and body are appropriate
   for a test.
6. Ask them to run fixture replay from the scratch working directory against
   the local receiver, using the saved filename, an explicit loopback IP,
   and expected status. This command works in PowerShell and Bash.

   ```sh
   hookline fixture replay --file pilot-synthetic.json --target http://127.0.0.1:3000 --expect-status 200 --timeout 5s
   ```

   Pass when the command reports the expected status and the receiver shows
   `/hooks/demo?source=local` with the synthetic body. If time permits, ask
   how they would keep this fixture as a regression test and what they would
   change before using a real case.
7. Stop Hookline with `q` and the receiver with Ctrl+C. Remove the
   temporary data directory and scratch files with the participant. Do not
   inspect or copy their contents.

Use the task gates rather than a single overall impression. A task can pass
with a hint, but record the hint and elapsed time. A participant who falls
back to their usual tool still provides useful evidence. Record the point
where they switched and why.

## Optional forwarding retest

Offer this only to a participant who has experienced an ingress or forwarding
blocker, and only after the main walkthrough. Use v0.4.0 or later
with `--forward`. Follow the
[local forwarding guide](SOURCE.md#local-forwarding-prototype).

Start the local receiver on `127.0.0.1:3000` and start Hookline with a
fresh data directory, listener on port 4041, and
`--forward http://127.0.0.1:3000`. Send only a synthetic request to the
Hookline listener. The retest passes when the capture is admitted, the
receiver gets the original body and query, and the original caller sees the
receiver’s status and body. Confirm the participant understands this
forwarded response differs from the ordinary capture acknowledgment.

Stop if the participant proposes a public ingress or production endpoint.
This prototype requires a literal loopback target on a different port. It
can return 413 for truncated requests, 503 when busy, 504 on downstream
timeout, 502 for other downstream failures or oversized responses, and 508
for the loop guard. Record the observed category and fallback.

## Follow-up

Within the agreed follow-up window, ask whether the participant had a second
webhook debugging session, reused Hookline, or kept and ran a fixture. Ask
what they used, what changed from the first session, and whether they
reproduced a real issue. Accept a no or no follow-up as a valid result.
Record the answer in the evidence log without requesting artifacts or
sensitive details.

## Recruitment and screening copy

Use or adapt this invitation. It is a draft for one-to-one recruitment and
does not claim that a pilot has happened.

> I’m preparing a small Hookline usability pilot for developers working on
> webhooks. Would you be willing to spend about 30 minutes trying a clean
> install and a synthetic capture-to-test-fixture workflow? I’ll record task
> timings, where the instructions or setup cause friction, and whether you
> fall back to your current tools. Please use synthetic or sanitized data.
> Don’t share production payloads, secrets, or customer information. You can
> skip any step or stop at any time. A separate optional session checks an
> unreleased local forwarding prototype if you have hit that specific
> blocker. Participation is not a testimonial and I won’t publish your name
> or comments without separate permission.

Ask these screening questions before scheduling:

- Are you currently building or debugging a webhook integration?
- How do you receive test webhooks today: provider CLI, tunnel, cURL, another
  tool, or another route?
- Have you had a problem getting events into a local handler? If yes, can you
  describe the blocker without sharing payloads or account details?
- Which OS and terminal will you use? Can you run a local Python receiver or
  would that be a setup barrier?
- Can you use synthetic or sanitized test data during a short session?
- Would you be open to a separate source-build session for a local forwarding
  prototype if you have hit an ingress blocker?

Recruit for five developers with active webhook work. Include a mix of
existing workflows. Reserve the optional forwarding retest for people who
actually report that blocker. Keep screening answers minimal and delete
contact details when scheduling and follow-up are complete.

## Evidence log

Copy one block per participant. Use a participant code. Do not enter names,
company names, URLs containing identifiers, payloads, tokens, signatures, or
other secrets.

```text
Participant code:
Date:
OS / terminal:
Webhook task active? yes / no
Current route: provider CLI / tunnel / cURL / other
Ingress or forwarding blocker described? yes / no
Install route: release archive / go install / other
Version seen:
Release install-to-version time:
Task | elapsed | outcome (pass / pass with hint / fallback / blocked / skipped) | friction score | hint or sanitized reason
Install
Start receiver and Hookline
First synthetic capture
Inspect request
Replay to receiver
Review and save fixture
Fixture replay command
Optional source forwarding retest (prototype / not offered / skipped)
Follow-up date:
Second debugging session? yes / no / unknown
Reproduced a real issue? yes / no / unknown
Reused Hookline or kept a test? yes / no / unknown
Fallback tool and point of switch:
Participant-stated reason:
Facilitator notes (sanitized, observations only):
```

Score 0 for completing without help, 1 for a small hint or brief retry,
2 for repeated help or a workaround, and 3 for abandoning the task or
switching tools. Capture the participant’s explanation alongside each score.
Time each task from start to completion, excluding unrelated interruptions.
Note approximate durations.

## Pilot decision thresholds

Apply the open workplan criteria after five participants and follow-up:

- The core repeat-use signal is directional: at least three participants
  reproduce a real issue and at least two reuse Hookline or keep a test.
- Prefer investment in fixture replay when participants want to retain and
  rerun cases. Prefer opt-in capture-and-forward when participants repeatedly
  need events delivered to their app immediately.
- When participants return to existing tools, investigate the stated reasons
  before expanding scope. Repeated install or upgrade friction can inform a
  package-channel decision.
- The forwarding prototype retest only informs whether the current workflow
  helps people with that specific blocker. It does not establish released
  feature readiness.
- Record missing follow-ups and skipped tasks as unknown, not as passes.
  Counts are directional evidence. Choose one next investment and cite the
  evidence and limitations. Do not turn observations into testimonials or
  product claims.
