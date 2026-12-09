---
status: accepted
date: 2026-12-09
---

# The audit job ships as `automap audit`

## Context

v1 shipped five jobs and left audit, reporting what a composition ships beyond the license warnings at extend time, until after v1 ([ADR-0059](0059-v1-jobs.md)). The map records each library's license as a fact and the lock carries it, so that a report is always possible ([ADR-0039](0039-licenses-are-facts-copyleft-warns-at-extend.md)). v1 has shipped. A developer shipping a game needs its third-party notices, and an AI game hackathon (Starfield Labs, 2026-11-30 to 2027-01-31) asks every entry to list each tool, model and API it used. The persona stays the framework-first indie ([ADR-0001](0001-primary-persona-framework-first-indie.md)); this serves them and the jam developer alike. Automap collects no telemetry ([ADR-0062](0062-no-telemetry-eval-suite-measures-success.md)).

## Options

1. **`automap audit`:** one command that reports what the composition ships and writes its third-party notices.
2. **A report only,** leaving notices to the developer.
3. **Keep audit deferred.**

## Decision

Option 1. `automap audit` reports, for each library in the composition, its version, pin, license and source, and the composition's toolchain and vcpkg release. It writes `THIRD_PARTY_NOTICES.md` with each library's license text, taken from the copyright files vcpkg installs.

Two things stay out: an architecture section for the README, which an agent can write from `show`, and a record of which AI models or agents worked on the project, which Automap never sees.

## Consequences

- Audit is one of Automap's jobs now, alongside start, extend, upgrade, adopt and eject.
- The license texts come from vcpkg, as the license facts in the lock do; the map gains no new data for them.
