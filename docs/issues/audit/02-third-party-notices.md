# 02: THIRD_PARTY_NOTICES.md from the build tree

**What to build:** `automap audit` writes `THIRD_PARTY_NOTICES.md` from the copyright files vcpkg installed in the build tree `verify` left for the platform. User stories 3, 4, 5.

**Blocked by:** 01

**Status:** done

- [x] With a build tree for the platform (the host's, or `--platform`), the file has a header naming the platform, a section per library in id order with its port's copyright text, then a section per other installed port in name order, without `vcpkg-*` helper ports; it is listed in `files_written`.
- [x] A library whose port left no copyright file, or that has no port, has its license expression and a `LICENSE_TEXT_MISSING(<library>)` warning.
- [x] Without the build tree, the entries are still returned, nothing is written, and the result fails `NOT_BUILT(<platform>)` with exit status 1, naming `automap verify --platform <platform>`.
