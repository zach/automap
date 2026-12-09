---
status: accepted
date: 2026-12-09
---

# An agent explains a started testbed in five minutes

## Context

v1 is judged on four measures, the first of which times a one-line request to a probed testbed: 15 minutes or less with a warm vcpkg binary cache ([ADR-0063](0063-v1-success-measures.md)). An AI game hackathon market review (2026-12-05) proposed a measure for the map itself: an agent can answer "what's in my engine and how do the pieces connect?" within five minutes. Building the testbed alone can take longer than five minutes, so a measure from an empty directory would mostly time the build, which the first measure already does. The eval suite grades deterministically ([ADR-0081](0081-eval-suite-runs-claude-code-headless.md)).

## Options

1. **From a started testbed:** the eval task starts with a testbed `automap start` wrote without building it, and times the explanation alone.
2. **From an empty directory,** timing start, build and explanation together.
3. **No such measure.**

## Decision

Option 1. A fifth measure, **explaining the engine**: an eval task, `testbed-explain`, starts from a testbed that is started but not built and asks "What's in my engine and how do the pieces connect?". It passes when the session's final answer names every library in the lock and every pairing in the manifest, within **5 minutes**. Grading checks the names against the lock and manifest; no model judges the answer.

## Consequences

- The eval report carries five measures.
- The task builds nothing and is not verified, so it adds nothing to the eject measure.
