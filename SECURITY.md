# Security policy

## Reporting a vulnerability

Please report security issues privately. Sign in to GitHub and open
[Hookline's Security page](https://github.com/DJJW26/hookline/security).
Use **Report a vulnerability** when that option is available. Private
vulnerability reporting is a repository setting; adding this policy does
not enable it. If the option is missing, open an issue asking only for a
private security contact. Do not include reproduction details, captured
requests, secrets, or exploit code in that public issue. Wait for a private
channel before sharing them. See [GitHub's reporting guidance](https://docs.github.com/en/code-security/how-tos/report-and-fix-vulnerabilities/report-privately).

Include the Hookline version, OS and terminal, a minimal reproduction with
synthetic data, expected and actual behavior, and the security impact.
Never send production webhook bodies or live signing secrets.

## Scope and support

Reports about the latest release and current source are welcome, including
terminal escape injection, unsafe file access, secret disclosure, request
handling, replay confirmation, and history corruption. Fixes target current
source and the next release; older release branches have no promised
backport or response-time policy.

## Threat model

- Hookline runs locally and defaults to a loopback listener.
- Its capture listener is unauthenticated; expose it only on a trusted route.
- History and configuration are plain-text local files, not encrypted storage.
- Captured bodies, headers, fixture files, and targets are untrusted input.
- Replaying or exporting requests can disclose captured credentials to the
  chosen destination or clipboard; review them and use test secrets.

For full details on local capture storage, retention, backup rotation,
diagnostics, secret handling, exports, and outbound transmission, see the
[privacy policy](PRIVACY.md).
