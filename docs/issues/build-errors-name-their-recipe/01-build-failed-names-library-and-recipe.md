# 01: BUILD_FAILED names its library and recipe

**What to build:** A failed build's failure names the library and the recipe whose file its first error is in, or the library whose port vcpkg failed building. User stories 1 to 3.

**Blocked by:** none

**Status:** done

- [x] A compile or link error in glue, on either path separator, names the binding, pairing or library recipe that wrote the file, and its library.
- [x] An error in a library's build fragment names the library's recipe.
- [x] A failed port build names its library; an error in the developer's code names nothing.
- [x] SPEC §5.4, the CLI result schema and the router skill's "Reading a verify result" say so.
