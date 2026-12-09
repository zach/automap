package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/zach/automap/internal/composition"
	"github.com/zach/automap/internal/mapmodel"
	"github.com/zach/automap/internal/verify"
)

// verifyCmd builds the composition in the current directory, runs its
// smoke test, and writes evidence (SPEC §5.4).
func verifyCmd(a *args, r *result) int {
	if _, err := os.Stat(manifestFile); os.IsNotExist(err) {
		r.Summary = "Nothing to verify: no " + manifestFile + " in the current directory."
		r.fail("NO_MANIFEST", "No composition here. Run automap start to create one, or automap adopt to adopt an existing engine.")
		return exitUsage
	}
	m, man, lock, status := loadComposition(a, r)
	if m == nil {
		return status
	}
	platform := a.value("platform")
	if platform == "" {
		platform = verify.HostPlatform()
	}
	if platform != verify.HostPlatform() {
		r.Summary = "verify runs on the host platform, " + verify.HostPlatform() + "."
		r.fail("USAGE", "Run verify on a "+platform+" machine to verify that platform.")
		return exitUsage
	}
	if seed := a.value("seed"); seed != "" {
		return runSeed(m, man, lock, platform, seed, r)
	}
	warnPrivateMaps(m, r)
	return runVerify(m, man, lock, platform, r)
}

// runVerify verifies on platform and records the outcome in r.
func runVerify(m *mapmodel.Map, man *composition.Manifest, lock *composition.Lock, platform string, r *result) int {
	if !contains(man.Platforms, platform) {
		r.Summary = "The composition doesn't target " + platform + "."
		r.fail("PLATFORM_NOT_IN_COMPOSITION("+platform+")", "The manifest's platforms are "+fmt.Sprint(man.Platforms)+".")
		return exitUsage
	}
	written, fails := regenerate(m, man, lock, ".")
	if fails != nil {
		return failWith(r, fails, "The composition's files can't be generated.", exitFailed)
	}
	r.FilesWritten = append(r.FilesWritten, written...)
	out := verify.Run(m, man, lock, verify.Options{Root: ".", Platform: platform, Evidence: true})
	r.Level = out.Level
	r.EvidenceFile = out.EvidenceFile
	for _, f := range out.Failures {
		r.Failures = append(r.Failures, failure{Code: f.Code, Rule: f.Rule, Library: f.Library, Recipe: f.Recipe, Message: f.Message, DetailsFile: f.DetailsFile})
	}
	for _, w := range out.Warnings {
		r.warn(w.Code, w.Message)
	}
	var unverifiable int
	for _, res := range out.Results {
		if res.Status == "unverifiable" && out.Level != "none" && out.Level != "builds" {
			unverifiable++
			code := "UNVERIFIABLE(" + res.Rule + ")"
			if res.Library != "" {
				code = "UNVERIFIABLE(" + res.Rule + "," + res.Library + ")"
			}
			r.Warnings = append(r.Warnings, warning{Code: code, Message: res.Reason})
		}
	}
	warnEvidence(r, compositionEvidence(m, man, lock, time.Now()))
	r.OK = len(r.Failures) == 0
	switch {
	case !r.OK:
		var rules int
		for _, f := range out.Failures {
			if f.Rule != "" {
				rules++
			}
		}
		detail := out.Failures[0].Code
		if rules > 0 {
			detail = fmt.Sprintf("%d probed %s failed", rules, plural(rules, "rule", "rules"))
		}
		r.Summary = fmt.Sprintf("Composition is %s on %s: %s.", out.Level, platform, detail)
		if out.Level == "none" {
			// No level was reached: say what happened instead.
			r.Summary = fmt.Sprintf("The composition didn't build on %s: %s.", platform, detail)
		}
		return exitFailed
	case unverifiable > 0:
		r.Summary = fmt.Sprintf("Composition is %s on %s: %d probed %s unverifiable.", out.Level, platform, unverifiable, plural(unverifiable, "rule", "rules"))
	default:
		r.Summary = fmt.Sprintf("Composition is %s on %s.", out.Level, platform)
	}
	return exitOK
}

// runSeed applies one seeded violation in a scratch copy of the
// composition, verifies there, and reports whether the rule's probe caught
// it. It writes no evidence (SPEC §6.1).
func runSeed(m *mapmodel.Map, man *composition.Manifest, lock *composition.Lock, platform, spec string, r *result) int {
	rule, library, _ := strings.Cut(spec, ":")
	var matches []verify.Seed
	for _, s := range verify.Seeds(m, man) {
		// A composition rule's seed is named by the library or pairing
		// whose recipe carries it.
		if s.Rule == rule && (library == "" || s.Library == library || s.Library == "" && s.Subject == library) {
			matches = append(matches, s)
		}
	}
	switch {
	case len(matches) == 0:
		r.Summary = "No seeded violation for " + spec + " applies to this composition."
		r.fail("UNKNOWN_SEED("+spec+")", "No recipe or contract in the composition seeds "+spec+".")
		return exitUsage
	case len(matches) > 1:
		var names []string
		for _, s := range matches {
			name := s.Library
			if name == "" {
				name = s.Subject
			}
			names = append(names, s.Rule+":"+name)
		}
		r.Summary = "More than one seeded violation matches " + spec + "."
		r.fail("USAGE", "Name the library: "+strings.Join(names, ", "))
		return exitUsage
	}
	seed := matches[0]
	scratch, err := os.MkdirTemp("", "automap-seed-")
	if err != nil {
		r.Summary = "Can't make a scratch copy."
		r.fail("SEED_FAILED", err.Error())
		return exitFailed
	}
	defer os.RemoveAll(scratch)
	if err := copyComposition(".", scratch); err == nil {
		err = verify.ApplySeed(scratch, seed)
	}
	if err != nil {
		r.Summary = "The seeded violation can't be applied."
		r.fail("SEED_FAILED", err.Error())
		return exitFailed
	}
	seeded := *man
	if raw, err := os.ReadFile(filepath.Join(scratch, composition.ManifestFile)); err == nil {
		json.Unmarshal(raw, &seeded)
	}
	if _, fails := regenerate(m, &seeded, lock, scratch); fails != nil {
		return failWith(r, fails, "The seeded composition's files can't be generated.", exitFailed)
	}
	// A seed run says whether a probe catches its violation; the level the
	// broken scratch copy reached isn't the composition's.
	out := verify.Run(m, &seeded, lock, verify.Options{Root: scratch, Platform: platform})
	for _, res := range out.Results {
		if res.Rule == seed.Rule && res.Library == seed.Library && res.Status == "fail" {
			r.OK = true
			r.Summary = fmt.Sprintf("The probe caught the seeded violation of %s: %s.", spec, res.FailureCode)
			if out.Level == "none" {
				// A rule the linker enforces is caught before anything runs.
				r.Summary = fmt.Sprintf("The build caught the seeded violation of %s at link time: %s.", spec, res.FailureCode)
			}
			return exitOK
		}
	}
	// The scratch copy goes away: keep the log that says why, the failing
	// run's or else the probe run's (ThreadSanitizer's for its rule).
	got, log := "it reported no failure", "build/automap/probe-"+platform+".log"
	if seed.Rule == verify.TSanRule {
		log = "build/automap/tsan-" + platform + ".log"
	}
	for _, f := range out.Failures {
		if f.Rule == "" {
			got, log = "the run failed with "+f.Code+" instead", f.DetailsFile
			break
		}
	}
	details := ""
	if data, err := os.ReadFile(filepath.Join(scratch, filepath.FromSlash(log))); err == nil && log != "" {
		details = "build/automap/seed-" + strings.NewReplacer(":", "-", "/", "-").Replace(spec) + ".log"
		os.MkdirAll("build/automap", 0o755)
		os.WriteFile(filepath.FromSlash(details), data, 0o644)
	}
	r.Summary = fmt.Sprintf("The probe didn't catch the seeded violation of %s.", spec)
	r.fail("SEED_NOT_CAUGHT("+spec+")", seed.Description+" The probe for "+seed.Rule+" didn't fail: "+got+".")
	r.Failures[len(r.Failures)-1].DetailsFile = details
	return exitFailed
}

// copyComposition copies a composition's files to dst, leaving out build
// output, evidence and version control.
func copyComposition(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		if d.IsDir() {
			switch filepath.ToSlash(rel) {
			case "build", "evidence", ".git":
				return filepath.SkipDir
			}
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dst, rel), data, 0o644)
	})
}

// loadComposition reads the manifest and lock in the current directory and
// the maps they name, and checks them against each other.
func loadComposition(a *args, r *result) (*mapmodel.Map, *composition.Manifest, *composition.Lock, int) {
	man, lock, status := readComposition(r)
	if man == nil {
		return nil, nil, nil, status
	}
	m, status := loadMap(a, r)
	if m == nil {
		return nil, nil, nil, status
	}
	if fails := composition.Check(m, man, lock); fails != nil {
		failWith(r, fails, "The composition doesn't match the map.", exitUsage)
		return nil, nil, nil, exitUsage
	}
	return m, man, lock, exitOK
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

// regenerate rewrites the files the CLI generates from the manifest and the
// lock (the choices header, automap.cmake, the vcpkg files and, unless the
// developer owns it, the startup) where they differ, so a choice edited in
// the manifest takes effect when the composition is verified. It returns
// the files it wrote.
func regenerate(m *mapmodel.Map, man *composition.Manifest, lock *composition.Lock, root string) ([]string, []composition.Failure) {
	return regenerateWith(m, man, lock, root, composition.ReadVendoredPorts(root))
}

// regenerateWith regenerates as regenerate does, with vendored as the
// ports vendored into the repo.
func regenerateWith(m *mapmodel.Map, man *composition.Manifest, lock *composition.Lock, root string, vendored map[string]string) ([]string, []composition.Failure) {
	plan, fails := composition.PlanStartup(m, man)
	if fails != nil {
		return nil, fails
	}
	files, fails := composition.Files(m, man, lock, plan, composition.FileOptions{RegistryURL: registryURL(m), Vendored: vendored})
	if fails != nil {
		return nil, fails
	}
	var written []string
	for _, p := range generatedFiles(man) {
		next, ok := files[p]
		if !ok || p == composition.ManifestFile || p == composition.LockFile {
			continue
		}
		file := filepath.Join(root, filepath.FromSlash(p))
		if current, err := os.ReadFile(file); err == nil && bytes.Equal(current, next) {
			continue
		}
		os.MkdirAll(filepath.Dir(file), 0o755)
		if err := os.WriteFile(file, next, 0o644); err == nil {
			written = append(written, p)
		}
	}
	return written, nil
}
