// Package verify builds a composition with CMake and vcpkg, runs its
// executable headless, and writes evidence at the level it reached (SPEC
// §6.2).
package verify

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/zach/automap/internal/composition"
	"github.com/zach/automap/internal/mapmodel"
)

// SmokeFrames is how many headless frames the smoke run runs (SPEC §5.6).
const SmokeFrames = 120

// smokeTimeout bounds the smoke run, so a hang fails instead of stalling.
const smokeTimeout = 2 * time.Minute

// Failure is one failed check, with its failure code and details file.
type Failure struct {
	Code        string
	Rule        string
	Library     string
	Recipe      string
	Message     string
	DetailsFile string
}

// Outcome is what one verification run reached.
type Outcome struct {
	Platform     string
	Level        string
	Results      []Result
	Failures     []Failure
	Warnings     []Failure // a code and a message each
	EvidenceFile string
}

// Options say where a verification run happens and what it writes.
type Options struct {
	Root     string // the composition's directory
	Platform string
	Evidence bool // write evidence/<platform>.json
}

// HostPlatform is the v1 platform id of the machine the CLI runs on.
func HostPlatform() string {
	arch := map[string]string{"amd64": "x64", "arm64": "arm64"}[runtime.GOARCH]
	switch runtime.GOOS {
	case "windows":
		return "windows-" + arch + "-msvc"
	case "darwin":
		return "macos-" + arch + "-appleclang"
	default:
		return "linux-" + arch + "-clang"
	}
}

// Run verifies a composition: it builds and runs the smoke test, then
// builds with AUTOMAP_PROBE in a separate directory and runs every probe,
// judges lifecycle order and platform targets from the probe run, assigns
// every applicable probed rule a status, and computes the level.
func Run(m *mapmodel.Map, man *composition.Manifest, lock *composition.Lock, opts Options) *Outcome {
	platform := opts.Platform
	out := &Outcome{Platform: platform}
	const logs = "build/automap"
	paths := struct{ build, probeBuild, buildLog, probeBuildLog, smokeLog, probeLog, results string }{
		build:         path.Join(logs, platform),
		probeBuild:    path.Join(logs, platform+"-probe"),
		buildLog:      path.Join(logs, "build-"+platform+".log"),
		probeBuildLog: path.Join(logs, "probe-build-"+platform+".log"),
		smokeLog:      path.Join(logs, "smoke-"+platform+".log"),
		probeLog:      path.Join(logs, "probe-"+platform+".log"),
		results:       path.Join(logs, "probe-results-"+platform+".json"),
	}
	in := func(p string) string { return filepath.Join(opts.Root, filepath.FromSlash(p)) }
	os.MkdirAll(in(logs), 0o755)
	os.Remove(in(paths.results))

	env := headlessEnv(m, man, platform)
	var built, smoked, probesRan, tsanRan bool
	var setAside []TSanReport
	var linked []Result // results the linker decided, such as MSVC's ABI define check
	// A system package a library needs and the machine lacks is named
	// before building: the alternative is a port build failing minutes in.
	lacking, warnings := missingPackages(m, man, platform)
	out.Warnings = warnings
	vcpkg, err := "", error(nil)
	if len(lacking) == 0 {
		vcpkg, err = VcpkgRoot(m)
	}
	if len(lacking) > 0 {
		out.Failures = append(out.Failures, lacking...)
	} else if err != nil {
		out.Failures = append(out.Failures, Failure{Code: "BUILD_FAILED", Message: err.Error()})
	} else if err := build(vcpkg, opts.Root, paths.build, paths.buildLog, platform, man.Executable.Target); err != nil {
		out.Failures = append(out.Failures, buildFailure(in(paths.buildLog), paths.buildLog, "", err, man, LibraryPorts(m, man, lock)))
		if log, err := os.ReadFile(in(paths.buildLog)); err == nil {
			if r := LinkMismatch(string(log)); r != nil {
				linked = append(linked, *r)
			}
		}
	} else {
		built = true
	}
	if built {
		if err := runExecutable(opts.Root, paths.build, paths.smokeLog, man.Executable.Target, env, ""); err != nil {
			out.Failures = append(out.Failures, Failure{Code: "SMOKE_FAILED", Message: err.Error(), DetailsFile: paths.smokeLog})
		} else {
			smoked = true
		}
	}
	reached := Level(built, smoked, false, nil)
	obs := Observed{Level: reached, Computed: linked}
	// The probes run even when the smoke run failed: a probe that records
	// its failure before startup stops, such as a library's ABI check,
	// says why.
	if built {
		if err := build(vcpkg, opts.Root, paths.probeBuild, paths.probeBuildLog, platform, man.Executable.Target, "-DAUTOMAP_PROBE=ON"); err != nil {
			out.Failures = append(out.Failures, buildFailure(in(paths.probeBuildLog), paths.probeBuildLog, "The probe build failed: ", err, man, LibraryPorts(m, man, lock)))
		} else {
			err := runExecutable(opts.Root, paths.probeBuild, paths.probeLog, man.Executable.Target, env, paths.results)
			harness, readErr := readResults(in(paths.results))
			switch {
			case readErr != nil && err != nil:
				out.Failures = append(out.Failures, Failure{Code: "PROBE_FAILED", Message: "The probe run failed: " + err.Error(), DetailsFile: paths.probeLog})
			case readErr != nil:
				out.Failures = append(out.Failures, Failure{Code: "PROBE_FAILED", Message: "The probe run wrote no results: " + readErr.Error(), DetailsFile: paths.probeLog})
			default:
				probesRan = true
				obs.Ran = true
				obs.Reported = harness.Results
				obs.Computed = append(obs.Computed, CheckLifecycle(DeclaredLifecycle(m, man), harness.InitSteps, harness.ShutdownSteps)...)
				obs.Computed = append(obs.Computed, CheckTargets(m, man))
				precision := "float"
				if p, ok := man.Choices["math-types"]["position_precision"].(string); ok {
					precision = p
				}
				obs.Computed = append(obs.Computed, CheckPrecision(precision, Precisions(m, man)))
				obs.Computed = append(obs.Computed, CheckDeterminism(Deterministic(m, man)))
				if err != nil {
					out.Failures = append(out.Failures, Failure{Code: "PROBE_FAILED", Message: "The probe run didn't exit cleanly: " + err.Error(), DetailsFile: paths.probeLog})
				}
				if rule := expectedRule(m, man, TSanRule); rule != nil && slices.Contains(rule.Platforms, platform) {
					result, aside := runTSan(vcpkg, opts.Root, platform, man.Executable.Target, env)
					obs.Computed = append(obs.Computed, result)
					tsanRan, setAside = true, aside
				}
			}
		}
	}
	out.Results = Results(ExpectedRules(m, man), platform, obs)
	out.Level = Level(built, smoked, probesRan, out.Results)
	texts := map[string]string{}
	for _, e := range ExpectedRules(m, man) {
		texts[e.Rule.ID] = e.Rule.Text
	}
	for _, r := range out.Results {
		if r.Status == "fail" {
			msg := r.Reason
			if msg == "" {
				msg = texts[r.Rule]
			}
			details := paths.probeLog
			if !built {
				details = paths.buildLog
			}
			if r.Rule == TSanRule {
				details = path.Join(logs, "tsan-"+platform+".log")
			}
			out.Failures = append(out.Failures, Failure{Code: r.FailureCode, Rule: r.Rule, Library: r.Library, Message: msg, DetailsFile: details})
		}
	}
	if !opts.Evidence {
		return out
	}
	evidence, err := Evidence(lock, EvidenceInput{
		LockFile:  in(composition.LockFile),
		Platform:  platform,
		Level:     out.Level,
		Compiler:  compilerVersion(platform),
		BuildType: "Debug",
		Env:       env,
		Time:      time.Now().UTC(),
		Results:   out.Results,
		TSan:      tsanRan,
		SetAside:  setAside,
	})
	if err != nil {
		out.Failures = append(out.Failures, Failure{Code: "EVIDENCE_FAILED", Message: err.Error()})
		return out
	}
	out.EvidenceFile = path.Join("evidence", platform+".json")
	if err := os.MkdirAll(in("evidence"), 0o755); err == nil {
		err = os.WriteFile(in(out.EvidenceFile), evidence, 0o644)
	}
	if err != nil {
		out.Failures = append(out.Failures, Failure{Code: "EVIDENCE_FAILED", Message: err.Error()})
	}
	return out
}

// buildFailure is the failure for a build that failed, with why from its
// log (file on disk, details as the result names it): FETCH_FAILED with
// the URL when vcpkg couldn't download something, and otherwise
// BUILD_FAILED with the log's first error and where in the composition it
// is: the library, and the recipe whose file it is in.
func buildFailure(file, details, prefix string, err error, man *composition.Manifest, ports map[string]string) Failure {
	f := Failure{Code: "BUILD_FAILED", Message: prefix + err.Error(), DetailsFile: details}
	log, readErr := os.ReadFile(file)
	if readErr != nil {
		return f
	}
	d := DiagnoseBuild(string(log))
	switch {
	case d.URL != "":
		f.Code = "FETCH_FAILED"
		f.Message = prefix + "vcpkg couldn't download " + d.URL
		if d.Excerpt != "" {
			f.Message += " (" + strings.TrimSuffix(strings.TrimPrefix(firstLine(d.Excerpt), "error: "), ".") + ")"
		}
		f.Message += ". If this machine's network blocks it, run automap vendor on a machine that reaches it and commit vendor/automap/, which builds with no network; the build log has the details."
	case d.Excerpt != "":
		f.Message += ":\n" + d.Excerpt
		a := Attribute(d.Excerpt, man, ports)
		f.Library, f.Recipe = a.Library, a.Recipe
		switch {
		case a.Recipe != "":
			f.Message += "\nThe error is in " + a.File + ", which recipe " + a.Recipe + " wrote for " + a.Library + ": automap show recipe " + a.Recipe + " --json has its adaptation notes."
		case a.Library != "":
			f.Message += "\nvcpkg failed building " + ports[a.Library] + ", the port " + a.Library + " comes from."
		}
	}
	return f
}

// LibraryPorts is the vcpkg port each library in the composition comes
// from, at the version the lock pins; an in-repo library has none.
func LibraryPorts(m *mapmodel.Map, man *composition.Manifest, lock *composition.Lock) map[string]string {
	out := map[string]string{}
	for _, lib := range man.Libraries() {
		l := m.Libraries[lib]
		if l == nil || lock == nil {
			continue
		}
		for _, v := range l.Versions {
			if v.Version == lock.Pins[lib].Version && v.BuildBackend != nil {
				out[lib] = v.BuildBackend.Vcpkg.Port
			}
		}
	}
	return out
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

// tsanProcedure is the ThreadSanitizer run, as the jobs contract states it.
const tsanProcedure = "separate Debug build with -fsanitize=thread; TSAN_OPTIONS=halt_on_error=0:exitcode=66; the executable run with --probe"

// expectedRule finds a probed rule that applies to the composition.
func expectedRule(m *mapmodel.Map, man *composition.Manifest, id string) *mapmodel.Rule {
	for _, e := range ExpectedRules(m, man) {
		if e.Rule.ID == id {
			return &e.Rule
		}
	}
	return nil
}

// runTSan builds the composition with ThreadSanitizer in its own directory,
// runs it with --probe, and judges every report by the frame rule
// (ADR-0073): a report fails the rule when a frame of either access stack
// is in code the composition builds; the others are set aside.
func runTSan(vcpkg, root, platform, target string, env []string) (Result, []TSanReport) {
	r := Result{Rule: TSanRule}
	dir := path.Join("build/automap", platform+"-tsan")
	buildLog := path.Join("build/automap", "tsan-build-"+platform+".log")
	runLog := path.Join("build/automap", "tsan-"+platform+".log")
	flags := "-fsanitize=thread -g"
	triplet, contents := TSanTriplet(platform)
	triplets, _ := filepath.Abs(filepath.Join(root, "build", "automap", "tsan-triplets"))
	os.MkdirAll(triplets, 0o755)
	os.WriteFile(filepath.Join(triplets, triplet+".cmake"), []byte(contents), 0o644)
	if err := build(vcpkg, root, dir, buildLog, platform, target, "-DAUTOMAP_PROBE=ON",
		"-DVCPKG_OVERLAY_TRIPLETS="+triplets, "-DVCPKG_TARGET_TRIPLET="+triplet,
		"-DCMAKE_C_FLAGS="+flags, "-DCMAKE_CXX_FLAGS="+flags,
		"-DCMAKE_EXE_LINKER_FLAGS=-fsanitize=thread", "-DCMAKE_SHARED_LINKER_FLAGS=-fsanitize=thread"); err != nil {
		r.Status, r.Reason = "unverifiable", "The ThreadSanitizer build failed; "+buildLog+" has the details."
		return r, nil
	}
	results := path.Join("build/automap", "probe-results-tsan-"+platform+".json")
	stderr, err := runCapturing(root, dir, runLog, target, append(slices.Clone(env), "TSAN_OPTIONS=halt_on_error=0:exitcode=66"), results)
	reports := ParseTSan(stderr, target)
	if err != nil && len(reports) == 0 {
		r.Status, r.Reason = "unverifiable", "The ThreadSanitizer run didn't complete: "+err.Error()
		return r, nil
	}
	var aside []TSanReport
	for _, rep := range reports {
		if !rep.Counts {
			aside = append(aside, rep)
			continue
		}
		if r.Status != "fail" {
			r.Status, r.FailureCode = "fail", "TSAN_REPORT("+rep.Summary+")"
			r.Reason = "ThreadSanitizer reported " + rep.Summary + " with a frame in code the composition builds; " + runLog + " has the report."
		}
	}
	if r.Status == "" {
		r.Status = "pass"
	}
	return r, aside
}

// harnessResults is the probe harness's results file (SPEC §5.6).
type harnessResults struct {
	Results       []Result `json:"results"`
	InitSteps     []string `json:"init_steps"`
	ShutdownSteps []string `json:"shutdown_steps"`
}

func readResults(file string) (*harnessResults, error) {
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var h harnessResults
	if err := json.Unmarshal(raw, &h); err != nil {
		return nil, fmt.Errorf("%s isn't valid JSON: %v", file, err)
	}
	return &h, nil
}

// build configures and builds the executable through CMake with vcpkg's
// toolchain, logging to logFile, with extra configure arguments such as
// -DAUTOMAP_PROBE=ON for a probe build.
func build(vcpkg, root, buildDir, logFile, platform, target string, extra ...string) error {
	log, err := os.Create(filepath.Join(root, filepath.FromSlash(logFile)))
	if err != nil {
		return err
	}
	defer log.Close()
	if err := WriteVcpkgLock(root, filepath.Join(root, filepath.FromSlash(buildDir), "vcpkg_installed")); err != nil {
		return err
	}
	if err := SeedDownloads(vcpkg, root); err != nil {
		return err
	}
	configure := []string{"-S", root, "-B", filepath.Join(root, filepath.FromSlash(buildDir)), "-G", "Ninja",
		"-DCMAKE_BUILD_TYPE=Debug",
		"-DCMAKE_TOOLCHAIN_FILE=" + filepath.Join(vcpkg, "scripts", "buildsystems", "vcpkg.cmake")}
	configure = append(configure, extra...)
	cmdEnv := append(append(os.Environ(), "VCPKG_ROOT="+vcpkg), PythonEnv(root)...)
	switch {
	case strings.HasSuffix(platform, "-clang"):
		configure = append(configure, "-DCMAKE_C_COMPILER=clang", "-DCMAKE_CXX_COMPILER=clang++")
		cmdEnv = append(cmdEnv, "CC=clang", "CXX=clang++")
	case strings.HasSuffix(platform, "-msvc"):
		// MSVC comes from the Visual Studio developer environment the
		// command runs in.
		configure = append(configure, "-DCMAKE_C_COMPILER=cl", "-DCMAKE_CXX_COMPILER=cl")
	}
	for _, step := range [][]string{configure, {"--build", filepath.Join(root, filepath.FromSlash(buildDir)), "--target", target}} {
		fmt.Fprintf(log, "$ cmake %s\n", strings.Join(step, " "))
		cmd := exec.Command("cmake", step...)
		cmd.Stdout, cmd.Stderr, cmd.Env = log, log, cmdEnv
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("cmake %s failed (%v); the build log has the details", step[0], err)
		}
	}
	return nil
}

// runExecutable runs the executable headless for SmokeFrames frames, with
// --probe <results> when results isn't empty, and checks it exits cleanly.
func runExecutable(root, buildDir, logFile, target string, env []string, results string) error {
	_, err := runCapturing(root, buildDir, logFile, target, env, results)
	return err
}

// runCapturing runs the executable as runExecutable does and also returns
// what it wrote to stderr.
func runCapturing(root, buildDir, logFile, target string, env []string, results string) (string, error) {
	log, err := os.Create(filepath.Join(root, filepath.FromSlash(logFile)))
	if err != nil {
		return "", err
	}
	defer log.Close()
	exe, err := findExecutable(filepath.Join(root, filepath.FromSlash(buildDir)), target)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), smokeTimeout)
	defer cancel()
	args := []string{"--frames", fmt.Sprint(SmokeFrames)}
	if results != "" {
		abs, err := filepath.Abs(filepath.Join(root, filepath.FromSlash(results)))
		if err != nil {
			return "", err
		}
		args = append(args, "--probe", abs)
	}
	fmt.Fprintf(log, "$ %s %s %s\n", strings.Join(env, " "), exe, strings.Join(args, " "))
	cmd := exec.CommandContext(ctx, exe, args...)
	var stderr bytes.Buffer
	// Run from the executable's directory in the build tree: files a
	// library writes as it runs, such as imgui.ini, never land in the
	// developer's repo, and assets the build copies beside the executable
	// are found.
	cmd.Dir = filepath.Dir(exe)
	cmd.Stdout, cmd.Stderr = log, &stderr
	cmd.Env = append(os.Environ(), env...)
	err = cmd.Run()
	log.Write(stderr.Bytes())
	if ctx.Err() != nil {
		return stderr.String(), fmt.Errorf("%s ran %d frames for longer than %s", target, SmokeFrames, smokeTimeout)
	}
	if err != nil {
		if code := initFailed.FindString(stderr.String()); code != "" {
			return stderr.String(), fmt.Errorf("%s didn't start: %s (%v)", target, code, err)
		}
		return stderr.String(), fmt.Errorf("%s didn't run %d headless frames and shut down cleanly: %v", target, SmokeFrames, err)
	}
	return stderr.String(), nil
}

// findExecutable is the absolute path of the executable a target builds:
// at the build directory's root, where CMake puts a target the top-level
// CMakeLists.txt defines, or wherever in the build tree the project's own
// layout puts it.
func findExecutable(buildDir, target string) (string, error) {
	name := target
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	abs, err := filepath.Abs(buildDir)
	if err != nil {
		return "", err
	}
	isExecutable := func(p string) bool {
		info, err := os.Stat(p)
		return err == nil && info.Mode().IsRegular() && (runtime.GOOS == "windows" || info.Mode()&0o111 != 0)
	}
	if exe := filepath.Join(abs, name); isExecutable(exe) {
		return exe, nil
	}
	var found string
	filepath.WalkDir(abs, func(p string, d os.DirEntry, err error) error {
		if err != nil || found != "" {
			return filepath.SkipAll
		}
		if d.IsDir() {
			// vcpkg's packages and CMake's own files hold no target of the
			// project's.
			if d.Name() == "vcpkg_installed" || d.Name() == "CMakeFiles" {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Name() == name && isExecutable(p) {
			found = p
		}
		return nil
	})
	if found == "" {
		return "", fmt.Errorf("the build produced no executable named %s in %s: the manifest's executable target must be a CMake executable target", name, filepath.ToSlash(buildDir))
	}
	return found, nil
}

var initFailed = regexp.MustCompile(`INIT_FAILED\([^)]*\)`)

// headlessEnv is the environment each library's platform facts say it
// needs to run headless on the platform, such as STUB_WINDOW_HEADLESS=1.
func headlessEnv(m *mapmodel.Map, man *composition.Manifest, platform string) []string {
	assignment := regexp.MustCompile(`^[A-Z_][A-Z0-9_]*=\S*$`)
	var env []string
	for _, lib := range man.Libraries() {
		l := m.Libraries[lib]
		if l == nil {
			continue
		}
		// One setting for every platform, or one per platform id.
		var h string
		switch v := l.Newest().Facts["platform"]["headless"].(type) {
		case string:
			h = v
		case map[string]any:
			h, _ = v[platform].(string)
		}
		if assignment.MatchString(h) && !slices.Contains(env, h) {
			env = append(env, h)
		}
	}
	return env
}

// compilerVersion names the C++ compiler the platform builds with.
func compilerVersion(platform string) string {
	name, args := "c++", []string{"--version"}
	switch {
	case strings.HasSuffix(platform, "clang"):
		name = "clang++"
	case strings.HasSuffix(platform, "-gcc"):
		name = "g++"
	case strings.HasSuffix(platform, "-msvc"):
		// cl prints its version banner, to stderr, when run without
		// arguments.
		name, args = "cl", nil
	}
	out, _ := exec.Command(name, args...).CombinedOutput()
	first, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	if first == "" {
		return name
	}
	return strings.TrimSpace(first)
}

// EvidenceInput is what a verification run observed.
type EvidenceInput struct {
	LockFile  string
	Platform  string
	Level     string
	Compiler  string
	BuildType string
	Env       []string
	Time      time.Time
	Results   []Result
	TSan      bool         // whether a ThreadSanitizer run happened
	SetAside  []TSanReport // its reports wholly outside the composition's code
}

// Verifier is who produced a composition's evidence (ADR-0032): the
// developer's GitHub Actions workflow in their CI, signed when the job has
// an identity token to sign it with and the map is released or a git
// commit, or the developer's machine, unsigned. getenv reads the
// environment. It is a pure function of it.
func Verifier(mapRelease string, committed bool, getenv func(string) string) map[string]any {
	if getenv("GITHUB_ACTIONS") != "true" || getenv("GITHUB_WORKFLOW_REF") == "" {
		return map[string]any{"kind": "developer-local", "id": "local", "signed": false}
	}
	identity := getenv("ACTIONS_ID_TOKEN_REQUEST_URL") != "" && getenv("ACTIONS_ID_TOKEN_REQUEST_TOKEN") != ""
	return map[string]any{"kind": "developer-ci", "id": getenv("GITHUB_SERVER_URL") + "/" + getenv("GITHUB_WORKFLOW_REF"),
		"signed": identity && mapRelease != "unreleased" && committed}
}

// Evidence is the composition's evidence for one run: an in-toto v1
// Statement about the lock file, from the developer's machine or their CI
// (SPEC §4.9, §6.3).
func Evidence(lock *composition.Lock, in EvidenceInput) ([]byte, error) {
	raw, err := os.ReadFile(in.LockFile)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(raw)
	// A private map with uncommitted changes has no commit to read it back
	// from: evidence about it is never signed.
	committed := true
	for _, pm := range lock.PrivateMaps {
		committed = committed && pm.Commit != ""
	}
	environment := map[string]string{}
	for _, kv := range in.Env {
		k, v, _ := strings.Cut(kv, "=")
		environment[k] = v
	}
	conditions := map[string]any{
		"build_type":  in.BuildType,
		"compiler":    in.Compiler,
		"environment": environment,
		"sanitizers":  map[string]string{},
	}
	if in.TSan {
		conditions["sanitizers"] = map[string]string{"thread": tsanProcedure}
	}
	if img := os.Getenv("ImageOS"); img != "" {
		conditions["runner_image"] = img + " " + os.Getenv("ImageVersion")
	}
	statement := map[string]any{
		"_type":         "https://in-toto.io/Statement/v1",
		"subject":       []any{map[string]any{"name": composition.LockFile, "digest": map[string]string{"sha256": hex.EncodeToString(sum[:])}}},
		"predicateType": "https://github.com/zach/automap/evidence/v1",
		"predicate": map[string]any{
			"subject_kind":   "composition",
			"subject_detail": map[string]string{"lock_hash": lock.LockHash},
			"platform":       in.Platform,
			"level":          in.Level,
			"produced_at":    in.Time.Format(time.RFC3339),
			"map_release":    lock.MapRelease,
			"conditions":     conditions,
			"results":        in.Results,
			"verifier":       Verifier(lock.MapRelease, committed, os.Getenv),
		},
	}
	if len(in.SetAside) > 0 {
		var aside []map[string]string
		for _, r := range in.SetAside {
			aside = append(aside, map[string]string{"tool": "ThreadSanitizer", "summary": r.Summary,
				"reason": "Every frame of both access stacks is in code the composition doesn't build: " + strings.Join(r.Modules, ", ") + "."})
		}
		statement["predicate"].(map[string]any)["set_aside_reports"] = aside
	}
	out, err := json.MarshalIndent(statement, "", "  ")
	return append(out, '\n'), err
}
