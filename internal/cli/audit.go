package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/zach/automap/internal/composition"
	"github.com/zach/automap/internal/mapmodel"
	"github.com/zach/automap/internal/verify"
)

// NoticesFile is the third-party notices audit writes at the repo's root.
const NoticesFile = "THIRD_PARTY_NOTICES.md"

// audit reports what the composition ships, from the lock, the map and the
// composition's evidence, and writes its third-party notices from the
// copyright files vcpkg installed in the platform's build tree (ADR-0086).
// It builds nothing.
func audit(a *args, r *result) int {
	m, man, lock, status := loadForFetch(a, r)
	if m == nil {
		return status
	}
	platform := a.value("platform")
	if platform == "" {
		platform = verify.HostPlatform()
	}
	if !contains(man.Platforms, platform) {
		r.Summary = "The composition doesn't target " + platform + "."
		r.fail("PLATFORM_NOT_IN_COMPOSITION("+platform+")", "The manifest's platforms are "+fmt.Sprint(man.Platforms)+".")
		return exitUsage
	}

	libs := man.Libraries()
	sort.Strings(libs)
	slots := map[string][]string{}
	for slot, lib := range man.Slots {
		slots[lib] = append(slots[lib], slot)
	}
	type shipped struct {
		lib     *mapmodel.Library
		pin     composition.Pin
		port    string
		license string
	}
	var all []shipped
	for _, id := range libs {
		pin := lock.Pins[id]
		if p, ok := pin.Platforms[platform]; ok {
			pin = p
		}
		lib := m.Libraries[id]
		e := entry{"kind": "library", "id": id, "name": lib.Name, "version": pin.Version, "variant": pin.Variant,
			"content_hash": pin.ContentHash, "license": map[string]any{"spdx": lib.License.SPDX, "class": lib.License.Class}}
		if pin.Commit != "" {
			e["commit"] = pin.Commit
		}
		switch {
		case pin.Path != "":
			e["source"] = map[string]any{"path": pin.Path}
		case lib.Source != nil && lib.Source.URL != "":
			e["source"] = map[string]any{"url": lib.Source.URL}
		}
		sort.Strings(slots[id])
		e["slots"] = slots[id]
		r.Entries = append(r.Entries, e)

		s := shipped{lib: lib, pin: pin, license: lib.License.SPDX}
		if v := versionOf(lib, pin.Version); v != nil && v.BuildBackend != nil && pin.Path == "" {
			s.port = v.BuildBackend.Vcpkg.Port
		}
		all = append(all, s)
	}

	release := "map release " + lock.MapRelease
	if lock.MapRelease == "unreleased" {
		release = "an unreleased map"
	}
	summary := fmt.Sprintf("%d %s on %s, built with vcpkg %s at baseline %s", len(libs), plural(len(libs), "library", "libraries"),
		release, verify.VcpkgTool(m), vcpkgBaseline(m))
	for _, p := range man.Platforms {
		if c := evidenceCompiler(p); c != "" {
			summary += fmt.Sprintf("; %s on %s", c, p)
		}
	}

	share := installedShare(platform)
	if share == nil {
		r.Summary = summary + ". There is no build for " + platform + " to take license texts from."
		r.fail("NOT_BUILT("+platform+")", "Run automap verify --platform "+platform+" on a "+platform+" machine, then audit again to write "+NoticesFile+".")
		return exitFailed
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# Third-party notices\n\nThe libraries in this composition and the other ports vcpkg installed for it, with their license texts, as built for %s. Written by `automap audit`.\n", platform)
	named := map[string]bool{}
	for _, s := range all {
		fmt.Fprintf(&b, "\n## %s %s\n\nLicense: %s.", s.lib.Name, s.pin.Version, s.license)
		if s.lib.Source != nil && s.lib.Source.URL != "" && s.pin.Path == "" {
			fmt.Fprintf(&b, " Source: %s.", s.lib.Source.URL)
		}
		b.WriteString("\n")
		text, ok := share[s.port]
		if s.port != "" {
			named[s.port] = true
		}
		if !ok {
			r.warn("LICENSE_TEXT_MISSING("+s.lib.ID+")", fmt.Sprintf("No copyright file for %s in the %s build: its notice has the license expression %s alone.", s.lib.ID, platform, s.license))
			continue
		}
		writeText(&b, text)
	}
	var others []string
	for port := range share {
		if !named[port] && !strings.HasPrefix(port, "vcpkg-") {
			others = append(others, port)
		}
	}
	sort.Strings(others)
	for _, port := range others {
		fmt.Fprintf(&b, "\n## %s (vcpkg port)\n", port)
		writeText(&b, share[port])
	}
	if err := os.WriteFile(NoticesFile, []byte(b.String()), 0o644); err != nil {
		r.Summary = NoticesFile + " can't be written."
		r.fail("NOTICES_NOT_WRITTEN", err.Error())
		return exitFailed
	}
	r.FilesWritten = append(r.FilesWritten, NoticesFile)
	r.OK = true
	r.Summary = summary + ". Wrote " + NoticesFile + " from the " + platform + " build."
	return exitOK
}

// writeText writes a license text as a fenced block, fenced with more
// backticks than any run in it.
func writeText(b *strings.Builder, text string) {
	fence := "```"
	for strings.Contains(text, fence) {
		fence += "`"
	}
	fmt.Fprintf(b, "\n%s\n%s\n%s\n", fence, strings.TrimRight(text, "\n"), fence)
}

// installedShare reads the copyright file of every port vcpkg installed in
// the platform's build tree, by port, or returns nil when there is no
// build tree.
func installedShare(platform string) map[string]string {
	installed := filepath.Join("build", "automap", platform, "vcpkg_installed")
	triplets, err := os.ReadDir(installed)
	if err != nil {
		return nil
	}
	out := map[string]string{}
	for _, t := range triplets {
		if !t.IsDir() || t.Name() == "vcpkg" {
			continue
		}
		ports, _ := os.ReadDir(filepath.Join(installed, t.Name(), "share"))
		for _, p := range ports {
			raw, err := os.ReadFile(filepath.Join(installed, t.Name(), "share", p.Name(), "copyright"))
			if err == nil {
				out[p.Name()] = string(raw)
			}
		}
	}
	return out
}

// evidenceCompiler is the compiler the composition's evidence for a
// platform names, or "".
func evidenceCompiler(platform string) string {
	raw, err := os.ReadFile(filepath.Join("evidence", platform+".json"))
	if err != nil {
		return ""
	}
	var e struct {
		Predicate struct {
			Conditions struct {
				Compiler string `json:"compiler"`
			} `json:"conditions"`
		} `json:"predicate"`
	}
	json.Unmarshal(raw, &e)
	return e.Predicate.Conditions.Compiler
}

// vcpkgBaseline is the curated registry's baseline the public map names.
func vcpkgBaseline(m *mapmodel.Map) string {
	var bb struct {
		Vcpkg struct {
			Baseline string `json:"baseline"`
		} `json:"vcpkg"`
	}
	json.Unmarshal(m.Maps[0].BuildBackend, &bb)
	return bb.Vcpkg.Baseline
}

// versionOf is a library's version with the given number, or nil.
func versionOf(l *mapmodel.Library, version string) *mapmodel.Version {
	for i := range l.Versions {
		if l.Versions[i].Version == version {
			return &l.Versions[i]
		}
	}
	return nil
}
