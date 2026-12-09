# 01: automap audit reports what the composition ships

**What to build:** `automap audit` reads the lock, the map and the composition's evidence and returns an entry per library with its version, variant, pin, license and source, and a summary naming the map release, the vcpkg release and each platform's compiler. User stories 1, 2.

**Blocked by:** none

**Status:** ready-for-agent

- [ ] `automap audit --json` in a composition returns one entry per library, sorted by id, with `library`, `name`, `version`, `variant`, `commit`, `content_hash`, `license` (`spdx`, `class`), `source` and `slots`.
- [ ] The summary names the map release, the vcpkg tool release and baseline, and the compiler from each `evidence/<platform>.json` present.
- [ ] Outside a composition it fails as `verify` does; a lock whose hash doesn't match is `LOCK_EDITED`.
- [ ] SPEC §5.4 and the usage name the command.
