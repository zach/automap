# AI game hackathon market review: evaluation

Evaluated 2026-12-05 to 2026-12-25. The product owner compiled a market review from an AI game hackathon and proposed six improvements. This note checks each against Automap's decisions and code, and records what the product owner decided for each.

## Sources

- The product owner's review, "Automap: Improvements from AI Game Hackathon Market Research", compiled 2026-12-05 and given in the build session that day. Its source event is the Starfield Labs "Ultimate AI Game Hackathon" (2026-11-30 to 2027-01-31).
- Automap at `main` on 2026-12-05: the spec, the ADRs, the CLI under `internal/`, and the research notes [04](04-agent-ecosystem.md) and [05](05-developer-needs-2026.md).
- The Evals workflow's run [48257787739](https://github.com/zach/automap/actions/runs/48257787739) (2026-12-09).

**[Reported]** marks a fact about the event or the market taken from the review and not checked against its sources here; **[Verified]** marks what was read in Automap's repo or measured by a run; **[Inference]** marks a reading.

## What the review reports

- **[Reported]** The event is a nine-week online build themed on "build your own game". Its page offers one piece of tooling: an MCP server URL and a Claude Code command.
- **[Reported]** A submission needs a demo or pitch video of at most five minutes, a public GitHub repo, a working live-demo URL, and a list of every tool, model and API used. Entries are scored 1 to 5 on use of AI and event tools, originality, business value and presentation.
- **[Reported]** Unity has an official MCP server, and community servers cover Godot, Unreal and Roblox. Each lets the agent see the editor or project, run the game and capture debug output, and each assumes a fixed engine.
- **[Inference]** None of them describes an engine assembled from libraries, which is what the map does.

## The six improvements against Automap's decisions

| # | Improvement | What Automap had, or what it conflicts with | Decision |
| --- | --- | --- | --- |
| 1 | An MCP server installed with one command | **[Verified]** The persona's agents all have shells, and first-party guidance prefers a CLI where one exists ([04](04-agent-ecosystem.md), [ADR-0045](../adr/0045-no-mcp-server-in-v1.md)); `find`, `show` and the router skill already give an agent the map. | No MCP server. Its success measure became the `testbed-explain` eval and a fifth measure ([ADR-0087](../adr/0087-an-agent-explains-a-started-testbed-in-five-minutes.md)). |
| 2 | A build, run and observe loop | **[Verified]** `verify` already builds, runs the smoke test and probes, and returns failure codes with a failed build's first error. A runtime endpoint in the engine conflicts with [ADR-0008](../adr/0008-no-automap-runtime-dependency.md). | No runtime endpoint. `BUILD_FAILED` now names the library and recipe its first error is in ([`build-errors-name-their-recipe`](../issues/build-errors-name-their-recipe/spec.md)). |
| 3 | Starter engines, an open-world one first | **[Verified]** One starter engine exists ([ADR-0058](../adr/0058-v1-catalog.md)). Vehicles, navmesh and world streaming would be new map coverage. | No new coverage for the hackathon. |
| 4 | Web builds as a core target | **[Verified]** SDL_GPU has no web backend, so web is a second graphics stack with its own bindings, pairings and evidence ([ADR-0056](../adr/0056-v1-platforms-desktop-only.md)). | Out of scope, as before. |
| 5 | Paperwork from the manifest | **[Verified]** The lock already carried each library's license ([ADR-0039](../adr/0039-licenses-are-facts-copyleft-warns-at-extend.md)), and audit was a job deferred past v1 ([ADR-0059](../adr/0059-v1-jobs.md)). | `automap audit` and `THIRD_PARTY_NOTICES.md` ([ADR-0086](../adr/0086-the-audit-job-ships-as-automap-audit.md)). No architecture README and no record of AI models used. |
| 6 | Demo recording | A replay package in the engine conflicts with [ADR-0008](../adr/0008-no-automap-runtime-dependency.md); as a library it would be new map coverage. | No new coverage for the hackathon. |

## The decision underneath

A hackathon entrant is the jam developer [ADR-0001](../adr/0001-primary-persona-framework-first-indie.md) set aside, largely because jams effectively require browser builds ([05](05-developer-needs-2026.md)). The product owner kept the framework-first indie as the primary persona and took from the review only what serves them too: items 5, the error-to-recipe part of 2, and the measure from 1.

## What was built and measured

- **[Verified]** `automap audit`, build errors that name their recipe, and the `testbed-explain` eval task are on `main` (pull requests #95, #96 and #97).
- **[Verified]** `testbed-explain`'s first run passed in 29 seconds against the 5-minute target, on `claude-opus-5-5`, for $0.20. The answer gave each library's slot, version, variant and license, the shared interfaces, each binding, the Dear ImGui and SDL3 pairing, and the startup order.

## The hackathon entry

The product owner chose to enter with a small game on the existing starter engine, with `automap audit` producing its technology list and notices, and no new map coverage. **[Inference]** With no web build, the entry's live-demo URL can't be a playable browser build; what the event accepts in its place wasn't checked.
