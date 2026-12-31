# Documentation map

| Question | Source of truth |
|---|---|
| What does the released binary do? | [README](../README.md) |
| What changed, including unreleased behavior? | [Changelog](../CHANGELOG.md) |
| What needs to land before tagging the next version? | [Release candidate](RELEASE_CANDIDATE.md) |
| How do I run an end-to-end example? | [Recipes](RECIPES.md), using synthetic data |
| How does the current checkout work? | [Architecture](ARCHITECTURE.md) and [source guide](SOURCE.md) |
| Where are current default limits documented? | [Source limits table](SOURCE.md#limits); code and tests define the contract |
| How do I contribute or verify a change? | [Contributing](../CONTRIBUTING.md); [AGENTS.md](../AGENTS.md) maps code and invariants |
| What work is open? | [Workplan](WORKPLAN.md) |
| How do I run and evaluate the developer pilot? | [Pilot guide](PILOT.md) |
| Which architecture audit findings have regression coverage? | [Architecture audit status](AUDIT_STATUS.md) |
| What did we decide about MCP and package distribution? | [Roadmap decisions](ROADMAP_DECISIONS.md) |
| How do I report a security issue? | [Security policy](../SECURITY.md) |
| How does Hookline store, retain, export, and send data? | [Privacy policy](../PRIVACY.md) |

The [released limits table](../README.md#capture-limits) describes v0.4.0.
Keep current numeric limits in the source guide instead of repeating them
in architecture prose. When changing a limit, update its code, tests, and
source table together. Release the matching README changes with the binary.

## Historical records

The [original specification](../SPEC.md), [MVP report](REPORT.md),
[QA findings](FINDINGS.md), [release checklists](history/release-checklists.md),
and [v0.2.0](releases/v0.2.0.md) / [v0.3.0](releases/v0.3.0.md) release
notes retain their provenance and stable paths. They record what was
planned or verified at the time, rather than defining current behavior.
Existing release notes remain available; new release notes come from the
changelog. The [architecture audit](ARCHITECTURAL_AUDIT.md) records a
specific source snapshot.
