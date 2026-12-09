package verify_test

import (
	"testing"

	"github.com/zach/automap/internal/composition"
	"github.com/zach/automap/internal/verify"
)

// A testbed's composition: two libraries, their glue, and the ports they
// come from.
func attributionManifest() (*composition.Manifest, map[string]string) {
	man := &composition.Manifest{
		Slots: map[string]string{"windowing": "sdl3", "tools-ui": "dear-imgui"},
		Glue: composition.Glue{
			Bindings: map[string]composition.GlueEntry{"sdl3/allocation": {Files: []string{"glue/sdl3/sdl3_allocation.cpp"}}},
			Pairings: map[string]composition.GlueEntry{"dear-imgui/sdl3": {Files: []string{"glue/dear-imgui--sdl3/imgui_sdl3_gpu.cpp"}}},
			Setup:    map[string]composition.GlueEntry{"sdl3": {Files: []string{"glue/sdl3/sdl3_setup.cpp"}}},
		},
	}
	return man, map[string]string{"sdl3": "sdl3", "dear-imgui": "imgui"}
}

// A build error in composition glue names the recipe the glue came from,
// so the agent reads that recipe's adaptation notes; an error elsewhere
// names nothing.
func TestABuildErrorNamesTheRecipeItIsIn(t *testing.T) {
	man, ports := attributionManifest()
	for _, c := range []struct {
		name, excerpt         string
		library, recipe, file string
	}{
		{"compile error in a binding's glue",
			"/home/dev/game/glue/sdl3/sdl3_allocation.cpp:12:3: error: no member named 'SDL_malloc_func'",
			"sdl3", "sdl3--allocation", "glue/sdl3/sdl3_allocation.cpp"},
		{"compile error in a pairing's glue, on Windows",
			`C:\dev\game\glue\dear-imgui--sdl3\imgui_sdl3_gpu.cpp(40): error C2065: 'ImGui_ImplSDLGPU3_Init': undeclared identifier`,
			"dear-imgui", "dear-imgui--sdl3", "glue/dear-imgui--sdl3/imgui_sdl3_gpu.cpp"},
		{"link error in setup glue's object",
			"/usr/bin/ld: CMakeFiles/game.dir/glue/sdl3/sdl3_setup.cpp.o: in function `am_setup_sdl3':\nundefined reference to `SDL_CreateGPUDevice'",
			"sdl3", "sdl3", "glue/sdl3/sdl3_setup.cpp"},
		{"a library's build fragment",
			"CMake Error at cmake/automap/dear-imgui.cmake:3 (find_package):",
			"dear-imgui", "dear-imgui", "cmake/automap/dear-imgui.cmake"},
		{"vcpkg failing to build a library's port",
			"error: building imgui:x64-linux failed with: BUILD_FAILED",
			"dear-imgui", "", ""},
		{"the developer's own code",
			"/home/dev/game/game/app/main.cpp:42:5: error: use of undeclared identifier 'frame_count'",
			"", "", ""},
	} {
		a := verify.Attribute(c.excerpt, man, ports)
		if a.Library != c.library || a.Recipe != c.recipe || a.File != c.file {
			t.Errorf("%s: attributed to library %q, recipe %q, file %q; want %q, %q, %q", c.name, a.Library, a.Recipe, a.File, c.library, c.recipe, c.file)
		}
	}
}
