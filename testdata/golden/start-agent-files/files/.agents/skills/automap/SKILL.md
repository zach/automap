---
name: automap
description: Compose, extend and verify a C++ game engine built from libraries, with Automap's map of slots, contracts, pairings and recipes and its automap CLI. Use whenever the user asks to start an engine or testbed, add or swap a library, or check that the engine's libraries are wired together correctly.
metadata:
  automap-cli-version: "0.0.0-dev"
---

# Automap

Automap describes an engine as a **composition**: which library fills each **slot**, and where the **glue** lives for each **binding** (a library connected to one of Automap's contracts) and each **pairing** (two libraries integrated directly). The **manifest** (`automap.manifest.json`) declares it; the **lock** (`automap.lock.json`) pins it; **probes** decide whether glue works; **evidence** records what passed. This skill was written by automap 0.0.0-dev; the CLI rewrites it when a newer CLI runs.

Always pass `--json` and act on the result: `ok`, a one-line `summary`, the `level` reached, and `failures`, each with a failure `code` and a `details_file`.

## Which command

| The user wants to | Run |
| --- | --- |
| a new testbed with some libraries | `automap start --with <library>[:<variant>]... --json` |
| to add or swap in a library | `automap extend <library>[:<variant>] [--slot <slot>]... --json` |
| to take a library out | `automap remove <library> --json` |
| a newer map release, for every library or the ones named | `automap upgrade [<library>...] [--map-release <release>] --json` |
| the lock brought up to date after editing the manifest or a private map | `automap resolve --json` |
| to know whether the engine is wired correctly | `automap verify --json` |
| to know whether the map has a library for something | `automap find <words> --json`, or `automap find --slot <slot> --json` |
| a library's facts, hooks and variants | `automap show library <id> --json` |
| what the engine is built with, its licenses, or third-party notices to ship (before a release, or a jam or hackathon submission) | `automap audit --json`, after `automap verify` on the platform you ship |
| to turn the testbed into a game, build a release or ship it | read [`game.md`](game.md), beside this file |
| a library the map doesn't have, or a patched one | read [`private-maps.md`](private-maps.md), beside this file |
| to change the composition some other way | see **Changing a composition** below |

`automap help` lists every command and `automap help <command>` its flags.

`audit` builds nothing: its entries are the composition's libraries with their versions, pins, licenses and sources, and its summary names the map release, the vcpkg release and each platform's compiler, which together answer "what is this built with?". It writes `THIRD_PARTY_NOTICES.md` from the license texts vcpkg installed in the platform's `verify` build; `NOT_BUILT(<platform>)` means there is none yet, and `LICENSE_TEXT_MISSING(<library>)` means that library's notice has its license expression alone, so add its license text by hand.

`start` writes the manifest, lock, vcpkg files, build fragments, glue and startup, then verifies on this machine. `extend` adds one library the same way: its slots, build fragment, bindings, setup glue and the glue of any pairing it completes, then re-resolves and verifies; it never overwrites glue already in the repo. A `LICENSE_WARNING(<library>)` warning means the library is copyleft or proprietary: tell the developer why before going on. Each library fills every slot it can unless `--slot <slot>=<library>` says otherwise. A library's variant comes after a colon, such as `dear-imgui:docking`. `start` reads the newest map release and the lock records it; later commands, `extend` included, read the release the lock records. Once a release is cached, everything but fetching works offline.

`upgrade` moves the composition to the newest map release (or the one named), re-resolves the libraries named (all of them by default; the others stay at their versions), updates glue and build fragments the developer hasn't changed since the old release, and verifies. A `GLUE_DIVERGED(<file>)` warning means the developer changed that file and the reference changed too: the file is left as it is, with the new reference beside it as `<file>.reference`. Carry over what applies from the reference using the recipe's adaptation notes (`automap show recipe <id> --json`), delete the `.reference` file, and run `automap verify`.

## Reading a verify result

The `level` is the highest one reached: `none` (didn't build), `builds`, `smoke` (ran 120 headless frames and shut down cleanly) or `probed` (every applicable probed rule passed). Aim for `probed`.

- `SYSTEM_PACKAGE_MISSING(<package>)`: a library needs a system package this machine lacks; nothing was built. The message has the one `apt-get install` line for everything missing. As a warning, it is a package only a headless run needs, such as a software GPU driver.
- `BUILD_FAILED`: the message quotes the build log's first error; the details file is the whole log. When the error is in a file a recipe wrote, the failure's `library` and `recipe` name them: read that recipe's adaptation notes (`automap show recipe <recipe> --json`) before changing its glue or build fragment. With a `library` and no `recipe`, vcpkg failed building that library's port. With neither, the error is in your own code. Fix the build.
- `FETCH_FAILED`: vcpkg couldn't download a source, and the message names the URL. Retry if the network was down. If this machine's network blocks the URL, nothing in the repo is wrong: run `automap vendor --json` on a machine that reaches it and commit `vendor/automap/`, which builds with no network.
- `SMOKE_FAILED`: the executable crashed or didn't shut down cleanly. `INIT_FAILED(<call>)` names the startup call that failed.
- A rule's failure code, such as `ALLOC_HOOK_LATE(<library>)`, `INIT_ORDER(<step> before <step>)` or `ABI_DEFINE_MISMATCH(<define>)`, names the rule and library. Read the details file, then fix the glue it points at.
- An `UNVERIFIABLE(<rule>)` warning means no probe could check that rule; it keeps the composition below `probed`.
- `EVIDENCE_STALE(<subject>,<platform>)` and `EVIDENCE_BROKEN(<subject>,<platform>)` warnings are about Automap's published evidence for a binding or pairing at the lock's exact pins: stale is more than 30 days old, broken means Automap's latest run of it failed. Mention them to the developer; they don't change this composition's own level.

## Changing a composition

- **Removing a library**: `automap remove <library> --json`. It empties the library's slots, sets a choice that named one of them (such as `profiling-slot`) back to its default, deletes the library's glue and build fragment where you haven't changed them, and verifies. A `GLUE_LEFT(<file>)` warning names a file it left because you changed it.
- **A choice** (`choices` in the manifest, such as `diagnostics.profiler`): edit the manifest and run `automap verify --json`, which rewrites the choices header.
- **The executable** (`executable` in the manifest): edit it and run `automap verify --json`; [`game.md`](game.md) has the rules.
- **A library's variant, the platforms, or which library fills a slot**: edit the manifest, then `automap resolve --json`.
- **A private map or an in-repo library that changed**: `automap resolve --json` re-pins it and updates the glue you haven't changed. It needn't be committed first; a `PRIVATE_MAP_UNCOMMITTED(<id>)` warning says the lock pins content with no commit behind it, which leaves evidence unsigned until you commit and resolve again.

`resolve` keeps the map release and every library's version; `upgrade` is the command that moves them. A `LOCK_MISMATCH` failure means the lock no longer matches the manifest or the maps, and says which of these to run. Never edit the lock.

## When the network blocks downloads

vcpkg downloads each library's source the first time it builds. `FETCH_FAILED` names the URL that failed. On a machine whose network refuses those URLs (many agent sandboxes do), the composition is not at fault and editing it won't help. On a machine with an open network, `automap vendor --json` copies the ports, sources, map release and evidence the composition needs into `vendor/automap/`; committed, it builds with no network and no caches. `automap fetch --json` fills the machine's own caches instead. Until then, verify in CI.

## Evidence in CI

`verify` writes `evidence/<platform>.json` beside the lock. Run on this machine it is marked unsigned; run in the repo's GitHub Actions with an identity token, it names the repo's workflow as its verifier. To verify on every platform the manifest targets, add this workflow as `.github/workflows/automap.yml`: it calls Automap's reference workflow, which runs one job per platform on GitHub's hosted runners with the CLI release this skill names, signs each platform's evidence with GitHub artifact attestations, commits it with its `.sigstore.json` bundle beside the lock, and uploads the build logs as the artifact `automap-logs-<platform>`.

```yaml
name: Automap
on:
  push:
    branches: [main]
  workflow_dispatch:
permissions:
  contents: write
  id-token: write
  attestations: write
jobs:
  verify:
    uses: zach/automap/.github/workflows/automap-verify.yml@main
```

Its inputs, under `with:`: `working-directory` when the composition isn't at the repo's root; `keep-build: true` to upload the built executable and what the build put beside it as `automap-build-<platform>`; `publish: false` to verify without committing evidence, as on a feature branch; `automap-version` to install another CLI release.

A workflow of your own gets the same evidence when each job: installs the CLI release this skill names and checks its SHA-256; installs the system packages the libraries need (`automap show library <id> --json`: `facts.platform.system_packages`, per platform, `apt` to build and `apt_headless` to run without a display); on Windows, runs in the MSVC developer environment; runs `automap verify --json`; and uploads `build/automap/*.log`, which the result's `details_file` names. For signed evidence the job also needs `permissions: { id-token: write, attestations: write }` and a step that attests the evidence file (`actions/attest-build-provenance` with `subject-path: evidence/<platform>.json`); commit the evidence with the attestation's bundle beside it as `evidence/<platform>.sigstore.json`.

## Adapting glue

Glue under `glue/` and the build fragments under `cmake/automap/` are the developer's: read and change them freely, starting from the recipe's notes (`automap show recipe <id> --json`). The probes, not resemblance to the reference glue, decide whether glue works. Never edit the files the CLI writes from the manifest: the choices header and the startup.

## Never

1. Never edit the lock by hand: only the CLI writes automap.lock.json.
2. Never create or claim evidence except by running the CLI.
3. Never weaken, skip or delete a probe to get a pass: fix the glue, or report the failure.
4. Never open an issue or pull request on an upstream project whose contribution policy bans AI-generated contributions (each library's contribution_policy in the map).

