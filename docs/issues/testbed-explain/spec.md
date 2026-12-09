# Testbed explain

**Status:** done

The product-wide spec is [`docs/spec/SPEC.md`](../../spec/SPEC.md); the decision is [ADR-0087](../../adr/0087-an-agent-explains-a-started-testbed-in-five-minutes.md). It comes from the AI game hackathon market review's one-command onboarding proposal: the product owner kept its success measure, an agent that can say what is in the engine and how the pieces connect, and left out an MCP server ([ADR-0045](../../adr/0045-no-mcp-server-in-v1.md)).

## Problem Statement

Nothing measures whether the map, the CLI and the router skill let an agent understand an engine it has just been handed. The eval suite times a request to a probed testbed, which is mostly the build.

## Solution

An eval task, `testbed-explain`, from a started testbed that hasn't been built, asks the agent what is in the engine and how the pieces connect, and grades the answer against the lock and the manifest. Its time is a fifth measure, met within 5 minutes.

## User Stories

1. As the product owner, I want to know an agent can explain a composition from the map and the CLI alone, within minutes, so that the map's value shows before any build.
2. As the product owner, I want the grading deterministic, so that runs compare.

## Implementation Decisions

- `pass.explains` marks the task; the runner neither verifies nor ejects it.
- The libraries come from `automap audit --json`, which reads the lock and map without building; the pairings from the manifest's glue.
- The answer passes when it names each library by id or name, compared on letters and digits alone, and has a line naming each pairing's two libraries. The task's 5-minute limit fails a longer session.
- The report's `measures.explain_engine` is the task's duration and whether it passed within 5 minutes.

## Testing Decisions

- Grading and the measure are pure functions tested below the runner; the task file is tested to load as an explain task with its limit.
- Running the task needs the product owner's approval, as every eval run does.
