package verify

import (
	"regexp"
	"sort"
	"strings"

	"github.com/zach/automap/internal/composition"
)

// Attribution is where in the composition a build error is: the library,
// and the recipe and file when the error is in a file a recipe wrote.
type Attribution struct {
	Library string
	Recipe  string
	File    string
}

var portBuildFailed = regexp.MustCompile(`building ([a-z0-9-]+):[a-z0-9-]+ failed`)

// Attribute finds where a build error's excerpt points in the composition:
// a glue file a binding, pairing or library recipe wrote, a library's build
// fragment, or the vcpkg port of a library (ports maps each library to its
// port). An error in the developer's own code is attributed to nothing. It
// is a pure function.
func Attribute(excerpt string, man *composition.Manifest, ports map[string]string) Attribution {
	text := strings.ReplaceAll(excerpt, `\`, "/")
	type owned struct{ file, library, recipe string }
	var files []owned
	add := func(entries map[string]composition.GlueEntry) {
		for key, e := range entries {
			library, _, _ := strings.Cut(key, "/")
			recipe := strings.ReplaceAll(key, "/", "--")
			for _, f := range e.Files {
				files = append(files, owned{f, library, recipe})
			}
		}
	}
	add(man.Glue.Bindings)
	add(man.Glue.Pairings)
	add(man.Glue.Setup)
	for _, lib := range man.Libraries() {
		files = append(files, owned{"cmake/automap/" + lib + ".cmake", lib, lib})
	}
	// The file named earliest in the excerpt is where the error is.
	best, at := owned{}, -1
	for _, o := range files {
		i := strings.Index(text, o.file)
		for i > 0 && text[i-1] != '/' && text[i-1] != ' ' && text[i-1] != '\n' && text[i-1] != '\'' && text[i-1] != '"' {
			next := strings.Index(text[i+1:], o.file)
			if next < 0 {
				i = -1
				break
			}
			i += 1 + next
		}
		if i >= 0 && (at < 0 || i < at || i == at && o.file < best.file) {
			best, at = o, i
		}
	}
	if at >= 0 {
		return Attribution{Library: best.library, Recipe: best.recipe, File: best.file}
	}
	if m := portBuildFailed.FindStringSubmatch(text); m != nil {
		libs := man.Libraries()
		sort.Strings(libs)
		for _, lib := range libs {
			if ports[lib] == m[1] {
				return Attribution{Library: lib}
			}
		}
	}
	return Attribution{}
}
