# Build errors name their recipe

**Status:** done

The product-wide spec is [`docs/spec/SPEC.md`](../../spec/SPEC.md); terms are in [`CONTEXT.md`](../../../CONTEXT.md). It comes from the AI game hackathon market review's run-and-observe loop: the product owner kept the part that ties a build error to the map, and left out a runtime endpoint in the engine ([ADR-0008](../../adr/0008-no-automap-runtime-dependency.md)).

## Problem Statement

A failed build's result quotes the build log's first error, but not where in the composition it is. An agent fixing it has to work out from the path that the file is glue a recipe wrote, which recipe, and that the recipe's adaptation notes say how to change it.

## Solution

`BUILD_FAILED` names the library and the recipe whose file the first error is in: glue a binding, pairing or library recipe wrote, or a library's build fragment. Where vcpkg failed building a port, it names the library the port is for. An error in the developer's own code names neither.

## User Stories

1. As a developer's agent, I want a build error in glue to name its recipe, so that I read the recipe's adaptation notes before changing the file.
2. As a developer's agent, I want a failed port build to name its library, so that I know which library to swap or pin.
3. As a developer's agent, I want an error in my own code to name nothing, so that I don't look in the map for it.

## Implementation Decisions

- The failure carries `library` and `recipe`; the CLI result schema gains `recipe` on failures.
- The file named earliest in the error excerpt decides, matched against the manifest's glue entries and `cmake/automap/<library>.cmake`, on either path separator. A binding `lib/contract` is recipe `lib--contract`, a pairing `a/b` is `a--b`, and setup glue and build fragments are the library's own recipe.
- `building <port>:<triplet> failed` names the library whose pinned version comes from that port.

## Testing Decisions

- The attribution is a pure function of the excerpt and the manifest, tested below the CLI.
- A build test breaks a binding's glue in the fixture testbed and checks `verify` names the library and recipe.
