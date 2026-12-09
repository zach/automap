# Audit

**Status:** done

The product-wide spec is [`docs/spec/SPEC.md`](../../spec/SPEC.md); this file is the feature spec the tickets in this directory are cut from. Terms are defined in [`CONTEXT.md`](../../../CONTEXT.md). The decision is [ADR-0086](../../adr/0086-the-audit-job-ships-as-automap-audit.md).

## Problem Statement

A developer shipping a game on an Automap composition has to credit every library in it and include each one's license text. A game jam or hackathon entry has to list every tool it was built with. Automap knows every library in the composition, its pin and its license, and vcpkg installs each port's license text beside it, but nothing gathers them: the developer or their agent writes the list and the notices by hand.

## Solution

`automap audit` reports what the composition ships, from the lock, the map and the composition's evidence, without building: one entry per library with its version, variant, pin, license and source, and in the summary the map release, the vcpkg release and each platform's compiler. It writes `THIRD_PARTY_NOTICES.md` from the build tree `verify` left: each library's license text from the copyright file vcpkg installed for its port, then every other port vcpkg installed for the composition.

## User Stories

1. As a developer's agent, I want one command that lists every library in my composition with its version, pin, license and source, so that I can answer "what is this built with?" without reading the lock and the map.
2. As a jam or hackathon entrant, I want the toolchain and the vcpkg release in the same report, so that the list of tools I submit is complete.
3. As a developer shipping a game, I want a third-party notices file with each library's license text, so that I meet the licenses' attribution terms without collecting them by hand.
4. As a developer shipping a game, I want the notices to cover the ports vcpkg installed alongside my libraries, so that a dependency I never named is credited too.
5. As a developer's agent, I want audit to tell me when there is no build to take license texts from, and which command makes one.
6. As a developer's agent, I want the router skill to say when to run audit, so that I reach for it before a release or a submission.

## Implementation Decisions

- `audit` reads the lock (refusing `LOCK_EDITED` as every command does) and the map release it records, and builds nothing.
- An entry is a library, as the CLI result schema's entries are: `kind` (`library`), `id`, `name`, `version`, `variant`, `commit`, `content_hash`, `license` (`spdx` and `class`), `source` (the map's `url`, or the in-repo `path`) and `slots`. Entries are sorted by library id.
- The summary names the map release, the vcpkg tool release and baseline from the map's build backend, and the compiler of each platform with `evidence/<platform>.json`.
- The notices come from `build/automap/<platform>/vcpkg_installed/<triplet>/share/<port>/copyright`. Libraries come first, in id order; two libraries from one port (stb_image and stb_truetype) each have their own section with the port's text. The other ports follow in name order. vcpkg's helper ports (`vcpkg-*`) are left out.
- `THIRD_PARTY_NOTICES.md` is rewritten on each run and listed in `files_written`. Its header names the platform its texts came from.
- Without the build tree, audit returns the entries, writes nothing, and fails `NOT_BUILT(<platform>)` with exit status 1.

## Testing Decisions

- CLI-level golden tests in a fixture repo with a lock, as every command has (ADR-0077). The build tree is a fixture directory holding `vcpkg_installed/<triplet>/share/<port>/copyright` files, so no test builds.
- The router skill's text is covered by the golden files the CLI writes.

## Out of Scope

- An architecture section for the README, and a record of the AI models or agents that worked on the project (ADR-0086).
- License compatibility analysis beyond the license class the map records.
