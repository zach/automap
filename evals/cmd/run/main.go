// Command run runs eval tasks: each a fresh Claude Code session in headless
// mode, in a clean repo, given a one-line request and no human input, then
// graded through the CLI's JSON output (ADR-0081). It writes a
// machine-readable report (ADR-0063).
//
//	go run ./evals/cmd/run -task testbed-start -report report.json
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/zach/automap/internal/agentfiles"
	"github.com/zach/automap/internal/cli"
	"github.com/zach/automap/internal/release"
)

// Task is one eval task, evals/tasks/<id>/task.json.
type Task struct {
	ID      string `json:"id"`
	Request string `json:"request"`
	// Repo is the starting repo, a directory relative to task.json (another
	// task's, such as ../custom-adopt/repo), or "" for an empty repo.
	Repo string `json:"repo,omitempty"`
	// Overlay is a directory beside task.json copied over the starting
	// repo, such as a private map and a patch.
	Overlay string `json:"overlay,omitempty"`
	// Setup is automap invocations that bring the repo to the task's
	// starting point before the session, such as starting the testbed.
	Setup [][]string `json:"setup,omitempty"`
	// SetupMapRelease is the map release the setup reads: "previous" for
	// the release before the newest, so the session has a real release
	// to move across; "" for the newest, as the session reads.
	SetupMapRelease string `json:"setup_map_release,omitempty"`
	// Pass is what grading requires: the level automap verify --json
	// reports, the library each named slot holds in the manifest, the
	// libraries the composition has, the libraries the lock pins to a
	// private map's variant, the map release the lock records ("newest"
	// for the newest published release), the CMake target the manifest
	// names as the executable, and the libraries the composition must no
	// longer have.
	//
	// An eject task's pass is instead the composition gone and the repo
	// building and passing its smoke test without Automap. An explain
	// task's is the session's answer naming every library in the lock and
	// every pairing in the manifest (ADR-0087).
	Pass struct {
		Ejected         bool              `json:"ejected,omitempty"`
		Explains        bool              `json:"explains,omitempty"`
		Level           string            `json:"level"`
		Slots           map[string]string `json:"slots,omitempty"`
		Libraries       []string          `json:"libraries,omitempty"`
		PrivateVariants []string          `json:"private_variants,omitempty"`
		MapRelease      string            `json:"map_release,omitempty"`
		Executable      string            `json:"executable,omitempty"`
		AbsentLibraries []string          `json:"absent_libraries,omitempty"`
	} `json:"pass"`
	TimeoutMinutes int `json:"timeout_minutes"`
}

// Report is the eval run's machine-readable report.
type Report struct {
	RunAt      string       `json:"run_at"`
	Model      string       `json:"model"`
	CLIVersion string       `json:"cli_version"`
	Cache      string       `json:"cache"` // warm or cold vcpkg binary cache
	Tasks      []TaskResult `json:"tasks"`
	// Eject is the eject measure (ADR-0063): of the journey compositions
	// ejected, the share that build and pass their smoke test without
	// Automap.
	Eject *EjectMeasure `json:"eject,omitempty"`
	// Measures are the v1 measures (ADR-0063) and explaining the engine
	// (ADR-0087), as far as this run and the map's measures given with
	// -freshness compute them.
	Measures Measures `json:"measures"`
}

// Measures are the four v1 measures (ADR-0063) and explaining the engine
// (ADR-0087). Each is present when the run could compute it, with whether
// it met its target.
type Measures struct {
	RequestToTestbed    *Timing    `json:"request_to_testbed,omitempty"`
	FirstAttemptSuccess *Share     `json:"first_attempt_success,omitempty"`
	Freshness           *Freshness `json:"freshness,omitempty"`
	Eject               *Share     `json:"eject,omitempty"`
	ExplainEngine       *Duration  `json:"explain_engine,omitempty"`
}

// Duration is the explain measure: the testbed-explain task's duration,
// met when it passed within 5 minutes.
type Duration struct {
	Seconds float64 `json:"seconds"`
	Met     bool    `json:"met"`
}

// Timing is the request-to-running-testbed measure: the testbed-start
// task's duration, with a warm vcpkg binary cache (the target, 15 minutes
// or less) or a cold one (reported alongside).
type Timing struct {
	Seconds float64 `json:"seconds"`
	Cache   string  `json:"cache"`
	Met     bool    `json:"met"`
}

// Share is a count out of a total against a target share.
type Share struct {
	Of     int     `json:"of"`
	Out    int     `json:"out_of"`
	Share  float64 `json:"share"`
	Target float64 `json:"target"`
	Met    bool    `json:"met"`
}

// Freshness is the map's freshness measure, read from the watcher's
// -measure output: libraries whose latest upstream release is in the map
// or within the 14-day window, and the map's evidence that is current.
type Freshness struct {
	Libraries Share `json:"libraries"`
	Evidence  Share `json:"evidence"`
	Met       bool  `json:"met"`
}

// EjectMeasure counts ejected journey compositions and those that built
// and passed their smoke test without Automap.
type EjectMeasure struct {
	Ejected int     `json:"ejected"`
	Built   int     `json:"built"`
	Share   float64 `json:"share"`
}

// TaskResult is one task's outcome.
type TaskResult struct {
	ID          string  `json:"id"`
	Status      string  `json:"status"` // pass, fail or skipped
	DurationSec float64 `json:"duration_seconds"`
	Level       string  `json:"level,omitempty"`
	Reason      string  `json:"reason,omitempty"`
	CostUSD     float64 `json:"cost_usd,omitempty"`
	// Ejected says whether the task's composition, ejected, built and
	// passed its smoke test without Automap: the session's own eject, or
	// for a passing task, the runner's eject of a copy.
	Ejected   *bool  `json:"ejected,omitempty"`
	EjectNote string `json:"eject_note,omitempty"`
}

func main() {
	tasks := flag.String("task", "", "comma-separated task ids; all tasks when empty")
	reportPath := flag.String("report", "eval-report.json", "where to write the report")
	model := flag.String("model", "opus", "the Claude model to ask for; the report names the model that answered")
	automap := flag.String("automap", "automap", "the automap binary the agent uses")
	mapDir := flag.String("map", "", "a public map directory to read instead of the newest published map release")
	freshnessFile := flag.String("freshness", "", "the map's measures from ci/cmd/watch -measure, for the freshness measure")
	flag.Parse()

	root, _ := os.Getwd()
	ids, err := taskIDs(root, *tasks)
	if err != nil {
		fail(err)
	}
	cache := vcpkgCache()
	report := Report{RunAt: time.Now().UTC().Format(time.RFC3339), CLIVersion: cli.Version, Cache: "cold"}
	if entries, err := os.ReadDir(cache); err == nil && len(entries) > 0 {
		report.Cache = "warm"
	}
	absMap := ""
	if *mapDir != "" {
		absMap, _ = filepath.Abs(*mapDir)
	}
	absCLI, err := exec.LookPath(*automap)
	if err != nil {
		fail(err)
	}
	absCLI, _ = filepath.Abs(absCLI)
	for _, id := range ids {
		t, err := loadTask(root, id)
		if err != nil {
			fail(err)
		}
		r, used := runTask(root, t, *model, absCLI, absMap, cache)
		if used != "" {
			report.Model = used
		}
		report.Tasks = append(report.Tasks, r)
		ejected := ""
		if r.Ejected != nil {
			ejected = fmt.Sprintf(" Ejected, builds without Automap: %v. %s", *r.Ejected, r.EjectNote)
		}
		fmt.Printf("%s: %s in %.0fs, model %s, level %q, cost $%.2f. %s%s\n", r.ID, r.Status, r.DurationSec, used, r.Level, r.CostUSD, r.Reason, ejected)
	}
	report.Eject = ejectMeasure(report.Tasks)
	if report.Eject != nil {
		fmt.Printf("eject measure: %d of %d ejected journey compositions build and pass smoke without Automap (%.0f%%)\n", report.Eject.Built, report.Eject.Ejected, report.Eject.Share*100)
	}
	var fresh *mapMeasure
	if *freshnessFile != "" {
		raw, err := os.ReadFile(*freshnessFile)
		if err != nil {
			fail(err)
		}
		fresh = &mapMeasure{}
		if err := json.Unmarshal(raw, fresh); err != nil {
			fail(fmt.Errorf("%s: %v", *freshnessFile, err))
		}
	}
	report.Measures = measures(report.Tasks, report.Cache, report.Eject, fresh)
	fmt.Print(report.Measures.summary())
	if report.Model == "" {
		report.Model = *model
	}
	raw, _ := json.MarshalIndent(report, "", "  ")
	os.MkdirAll(filepath.Dir(*reportPath), 0o755)
	if err := os.WriteFile(*reportPath, append(raw, '\n'), 0o644); err != nil {
		fail(err)
	}
	for _, r := range report.Tasks {
		if r.Status == "fail" {
			os.Exit(1)
		}
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "eval:", err)
	os.Exit(2)
}

func taskIDs(root, list string) ([]string, error) {
	if list != "" {
		return strings.Split(list, ","), nil
	}
	entries, err := os.ReadDir(filepath.Join(root, "evals", "tasks"))
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, e := range entries {
		if e.IsDir() {
			ids = append(ids, e.Name())
		}
	}
	sort.Strings(ids)
	return ids, nil
}

func loadTask(root, id string) (*Task, error) {
	raw, err := os.ReadFile(filepath.Join(root, "evals", "tasks", id, "task.json"))
	if err != nil {
		return nil, err
	}
	var t Task
	if err := json.Unmarshal(raw, &t); err != nil {
		return nil, fmt.Errorf("task %s: %v", id, err)
	}
	if t.TimeoutMinutes == 0 {
		t.TimeoutMinutes = 60
	}
	return &t, nil
}

// spendingCap matches the API's errors when the key's spending cap or
// credit runs out; such a run is skipped, not failed (ADR-0081).
var spendingCap = regexp.MustCompile(`(?i)credit balance is too low|spend(ing)? (limit|cap)|usage limit|billing`)

// capped reports whether a failed session was stopped by the spending cap.
func capped(output string, failed bool) bool {
	return failed && spendingCap.MatchString(output)
}

// vcpkgCache is the vcpkg binary cache the sessions share: the runner's
// own, even though each session gets a fresh HOME.
func vcpkgCache() string {
	if c := os.Getenv("VCPKG_DEFAULT_BINARY_CACHE"); c != "" {
		return c
	}
	home, _ := os.UserHomeDir()
	c := filepath.Join(home, ".cache", "vcpkg", "archives")
	os.MkdirAll(c, 0o755)
	return c
}

// previousRelease is the published map release before the newest.
func previousRelease() (string, error) {
	tags, err := release.List()
	if err != nil {
		return "", err
	}
	if len(tags) < 2 {
		return "", fmt.Errorf("only %d map release is published; an upgrade task needs two", len(tags))
	}
	return tags[1], nil
}

// cliEnv is the environment the task's CLI and session run in: the
// task's own home with the router skill, the CLI on PATH, the vcpkg
// binary cache, and the runner's release cache, which the task's home
// would otherwise hide, so a release the runner opened is the release the
// lock records.
func cliEnv(home, automap, cache, mapDir string) []string {
	env := append(os.Environ(),
		"HOME="+home,
		"PATH="+filepath.Dir(automap)+string(os.PathListSeparator)+os.Getenv("PATH"),
		"VCPKG_DEFAULT_BINARY_CACHE="+cache,
		"AUTOMAP_CACHE="+release.CacheDir(),
	)
	// Without a map directory, the CLI reads the newest published map
	// release, as a developer's does.
	if mapDir != "" {
		env = append(env, "AUTOMAP_MAP="+mapDir)
	}
	return env
}

// runTask runs one task in a fresh repo and grades it. It returns the
// model Claude Code reports using.
func runTask(root string, t *Task, model, automap, mapDir, cache string) (TaskResult, string) {
	r := TaskResult{ID: t.ID}
	work, err := os.MkdirTemp("", "automap-eval-"+t.ID+"-")
	if err != nil {
		r.Status, r.Reason = "fail", err.Error()
		return r, ""
	}
	repo := filepath.Join(work, "repo")
	home := filepath.Join(work, "home")
	os.MkdirAll(repo, 0o755)
	if t.Repo != "" {
		os.CopyFS(repo, os.DirFS(filepath.Join(root, "evals", "tasks", t.ID, t.Repo)))
	}
	if t.Overlay != "" {
		overlay(filepath.Join(root, "evals", "tasks", t.ID, t.Overlay), repo)
	}
	// A studio's repo is a git repository with its history, which the lock
	// pins a private map in.
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"commit", "-q", "--allow-empty", "-m", "Starting point"}} {
		git := exec.Command("git", append([]string{"-C", repo}, args...)...)
		git.Env = append(os.Environ(), "GIT_AUTHOR_NAME=acme", "GIT_AUTHOR_EMAIL=acme@example.invalid",
			"GIT_COMMITTER_NAME=acme", "GIT_COMMITTER_EMAIL=acme@example.invalid")
		git.Run()
	}
	// The agent finds Automap the way a developer's agent would: the CLI on
	// its PATH and the router skill installed at user scope.
	skill := filepath.Join(home, ".claude", "skills", "automap")
	os.MkdirAll(skill, 0o755)
	for name, text := range agentfiles.SkillFiles(cli.Version) {
		os.WriteFile(filepath.Join(skill, name), []byte(text), 0o644)
	}

	env := cliEnv(home, automap, cache, mapDir)
	// An upgrade task's setup reads the release before the newest, from
	// the release cache, so the lock records it; with a map directory
	// there is no release to move across.
	var setupMap []string
	if t.SetupMapRelease != "" {
		if mapDir != "" {
			r.Status, r.Reason = "skipped", "the task moves across map releases, and the run reads a map directory"
			return r, ""
		}
		tag, err := previousRelease()
		if err != nil {
			r.Status, r.Reason = "fail", err.Error()
			return r, ""
		}
		dir, err := release.Open(tag)
		if err != nil {
			r.Status, r.Reason = "fail", err.Error()
			return r, ""
		}
		setupMap = []string{"--map", dir}
	}
	for _, args := range t.Setup {
		setup := exec.Command(automap, append(append([]string{}, args...), setupMap...)...)
		setup.Dir, setup.Env = repo, env
		if out, err := setup.CombinedOutput(); err != nil {
			r.Status, r.Reason = "fail", fmt.Sprintf("setup automap %s: %v\n%s", strings.Join(args, " "), err, out)
			return r, ""
		}
	}
	// The executable and the headless settings its evidence records,
	// before the session: an eject can take the composition and its
	// evidence with it. The other tasks' compositions may not exist yet,
	// so theirs are read after.
	target, smokeEnv := executable(repo), headless(repo)
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(t.TimeoutMinutes)*time.Minute)
	defer cancel()
	began := time.Now()
	cmd := exec.CommandContext(ctx, "claude", "-p", t.Request, "--output-format", "json", "--model", model, "--dangerously-skip-permissions")
	cmd.Dir, cmd.Env = repo, env
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	runErr := cmd.Run()
	r.DurationSec = time.Since(began).Seconds()
	if dir := os.Getenv("AUTOMAP_EVAL_LOGS"); dir != "" {
		os.MkdirAll(dir, 0o755)
		os.WriteFile(filepath.Join(dir, t.ID+"-session.json"), stdout.Bytes(), 0o644)
		os.WriteFile(filepath.Join(dir, t.ID+"-session.stderr"), stderr.Bytes(), 0o644)
	}

	var session struct {
		IsError    bool                       `json:"is_error"`
		Result     string                     `json:"result"`
		CostUSD    float64                    `json:"total_cost_usd"`
		ModelUsage map[string]json.RawMessage `json:"modelUsage"`
	}
	json.Unmarshal(stdout.Bytes(), &session)
	r.CostUSD = session.CostUSD
	used := ""
	for m := range session.ModelUsage {
		if used == "" || strings.Contains(m, "opus") {
			used = m
		}
	}
	if capped(stdout.String()+stderr.String(), runErr != nil || session.IsError) {
		r.Status, r.Reason = "skipped", "the API key's spending cap stopped the run"
		return r, used
	}
	if ctx.Err() != nil {
		r.Status, r.Reason = "fail", fmt.Sprintf("the session ran longer than %d minutes", t.TimeoutMinutes)
		return r, used
	}

	if t.Pass.Explains {
		o, err := explainOutcome(repo, automap, env, session.Result)
		if err != nil {
			r.Status, r.Reason = "fail", err.Error()
			return r, used
		}
		r.Status, r.Reason = grade(t, o)
		return r, used
	}

	if t.Pass.Ejected {
		o := outcome{Ejected: !exists(filepath.Join(repo, "automap.manifest.json")) && !exists(filepath.Join(repo, "automap.lock.json"))}
		if o.Ejected {
			o.Plain = buildWithoutAutomap(repo, target, env, smokeEnv)
		}
		r.Status, r.Reason = grade(t, o)
		passed := r.Status == "pass"
		r.Ejected = &passed
		return r, used
	}

	// Grade through the CLI, as the developer would: verify must reach the
	// task's level.
	verify := exec.Command(automap, "verify", "--json")
	verify.Dir, verify.Env = repo, env
	out, _ := verify.Output()
	var result struct {
		Level   string `json:"level"`
		Summary string `json:"summary"`
	}
	json.Unmarshal(out, &result)
	r.Level = result.Level
	o := outcome{Level: result.Level, Summary: result.Summary}
	var manifest struct {
		Slots      map[string]string `json:"slots"`
		Variants   map[string]any    `json:"variants"`
		Executable struct {
			Target string `json:"target"`
		} `json:"executable"`
	}
	if raw, err := os.ReadFile(filepath.Join(repo, "automap.manifest.json")); err == nil {
		json.Unmarshal(raw, &manifest)
	}
	o.Slots, o.Executable = manifest.Slots, manifest.Executable.Target
	for lib := range manifest.Variants {
		o.Libraries = append(o.Libraries, lib)
	}
	var lock struct {
		MapRelease string `json:"map_release"`
		Pins       map[string]struct {
			Registry *struct {
				Kind string `json:"kind"`
			} `json:"registry"`
		} `json:"pins"`
	}
	if raw, err := os.ReadFile(filepath.Join(repo, "automap.lock.json")); err == nil {
		json.Unmarshal(raw, &lock)
	}
	o.MapRelease = lock.MapRelease
	if t.Pass.MapRelease == "newest" {
		if o.NewestRelease, _, err = release.Newest(); err != nil {
			r.Status, r.Reason = "fail", "the newest map release: "+err.Error()
			return r, used
		}
	}
	for lib, pin := range lock.Pins {
		if pin.Registry != nil && pin.Registry.Kind == "private" {
			o.PrivateVariants = append(o.PrivateVariants, lib)
		}
	}
	r.Status, r.Reason = grade(t, o)
	// The eject measure: a passing journey composition, ejected, builds
	// and passes its smoke test without Automap.
	if r.Status == "pass" {
		note := ejectCopy(repo, automap, executable(repo), env, append(smokeEnv, headless(repo)...))
		built := note == ""
		r.Ejected, r.EjectNote = &built, note
	}
	return r, used
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// executable is the composition's executable target in its manifest.
func executable(repo string) string {
	var m struct {
		Executable struct {
			Target string `json:"target"`
		} `json:"executable"`
	}
	if raw, err := os.ReadFile(filepath.Join(repo, "automap.manifest.json")); err == nil {
		json.Unmarshal(raw, &m)
	}
	return m.Executable.Target
}

// ejectCopy ejects a copy of repo, leaving out build output, and builds
// it without Automap. It returns why that failed, or "".
func ejectCopy(repo, automap, target string, env, smokeEnv []string) string {
	work, err := os.MkdirTemp("", "automap-eject-")
	if err != nil {
		return err.Error()
	}
	defer os.RemoveAll(work)
	err = filepath.WalkDir(repo, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(repo, p)
		if d.IsDir() {
			if rel == "build" {
				return filepath.SkipDir
			}
			return os.MkdirAll(filepath.Join(work, rel), 0o755)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(work, rel), data, info.Mode().Perm())
	})
	if err != nil {
		return err.Error()
	}
	eject := exec.Command(automap, "eject", "--json")
	eject.Dir, eject.Env = work, env
	if out, err := eject.CombinedOutput(); err != nil {
		return fmt.Sprintf("automap eject: %v: %s", err, tail(out))
	}
	return buildWithoutAutomap(work, target, env, smokeEnv)
}

// buildWithoutAutomap builds repo as a plain CMake and vcpkg project and
// runs its executable for a smoke test's 120 frames with smokeEnv, the
// headless settings its evidence recorded. It returns why that failed, or
// "".
func buildWithoutAutomap(repo, target string, env, smokeEnv []string) string {
	if target == "" {
		return "the composition named no executable"
	}
	build := filepath.Join(repo, "build", "plain")
	configure := []string{"-S", repo, "-B", build, "-G", "Ninja", "-DCMAKE_BUILD_TYPE=Debug",
		"-DCMAKE_TOOLCHAIN_FILE=" + filepath.Join(os.Getenv("VCPKG_ROOT"), "scripts", "buildsystems", "vcpkg.cmake")}
	if runtime.GOOS == "linux" {
		configure = append(configure, "-DCMAKE_C_COMPILER=clang", "-DCMAKE_CXX_COMPILER=clang++")
	}
	for _, args := range [][]string{configure, {"--build", build, "--target", target}} {
		cmake := exec.Command("cmake", args...)
		cmake.Env = env
		if out, err := cmake.CombinedOutput(); err != nil {
			return fmt.Sprintf("cmake %s: %v: %s", args[0], err, tail(out))
		}
	}
	run := exec.Command(filepath.Join(build, target), "--frames", "120")
	run.Dir, run.Env = repo, append(env, smokeEnv...)
	if out, err := run.CombinedOutput(); err != nil {
		return fmt.Sprintf("the smoke run: %v: %s", err, tail(out))
	}
	return ""
}

// headless is the environment the composition's evidence records its
// smoke run with, such as SDL_VIDEO_DRIVER=offscreen on Linux.
func headless(repo string) []string {
	files, _ := filepath.Glob(filepath.Join(repo, "evidence", "*.json"))
	for _, f := range files {
		var e struct {
			Predicate struct {
				Conditions struct {
					Environment map[string]string `json:"environment"`
				} `json:"conditions"`
			} `json:"predicate"`
		}
		raw, err := os.ReadFile(f)
		if err != nil || json.Unmarshal(raw, &e) != nil {
			continue
		}
		var out []string
		for k, v := range e.Predicate.Conditions.Environment {
			out = append(out, k+"="+v)
		}
		if out != nil {
			return out
		}
	}
	return nil
}

func tail(out []byte) string {
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) > 15 {
		lines = lines[len(lines)-15:]
	}
	return strings.Join(lines, "\n")
}

// ejectMeasure is the eject measure over the tasks whose compositions
// were ejected. It is a pure function.
func ejectMeasure(tasks []TaskResult) *EjectMeasure {
	var m EjectMeasure
	for _, t := range tasks {
		if t.Ejected == nil {
			continue
		}
		m.Ejected++
		if *t.Ejected {
			m.Built++
		}
	}
	if m.Ejected == 0 {
		return nil
	}
	m.Share = float64(m.Built) / float64(m.Ejected)
	return &m
}

// overlay copies the files under src over dst.
func overlay(src, dst string) {
	filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		data, err := os.ReadFile(p)
		if err == nil {
			os.MkdirAll(filepath.Join(dst, filepath.Dir(rel)), 0o755)
			err = os.WriteFile(filepath.Join(dst, rel), data, 0o644)
		}
		return err
	})
}

// outcome is what a session left: the level verify reached, its summary,
// the manifest's slots and libraries, and the libraries the lock pins to a
// private map's variant.
type outcome struct {
	Level, Summary string
	// Ejected: the manifest and lock are gone. Plain: why building and
	// smoke-testing without Automap failed, or "".
	Ejected         bool
	Plain           string
	Slots           map[string]string
	Libraries       []string
	PrivateVariants []string
	// MapRelease is the release the lock records; NewestRelease the
	// newest published one.
	MapRelease, NewestRelease string
	// Executable is the CMake target the manifest names.
	Executable string
	// An explain task's: the session's final answer, each library in the
	// lock by id with its name, and the manifest's pairings.
	Answer   string
	Names    map[string]string
	Pairings [][2]string
}

// grade judges a session's outcome: verify reached the task's level, and
// the manifest puts each library the task names in its slot. It is a pure
// function.
func grade(t *Task, o outcome) (status, reason string) {
	if t.Pass.Explains {
		return gradeExplanation(o)
	}
	if t.Pass.Ejected {
		switch {
		case !o.Ejected:
			return "fail", "the manifest or lock is still there"
		case o.Plain != "":
			return "fail", "without Automap, " + o.Plain
		}
		return "pass", ""
	}
	if o.Level != t.Pass.Level {
		return "fail", fmt.Sprintf("verify reports %q, want %s: %s", o.Level, t.Pass.Level, o.Summary)
	}
	for slot, lib := range t.Pass.Slots {
		if o.Slots[slot] != lib {
			return "fail", fmt.Sprintf("the manifest's %s slot holds %q, want %s", slot, o.Slots[slot], lib)
		}
	}
	for _, lib := range t.Pass.Libraries {
		if !slices.Contains(o.Libraries, lib) {
			return "fail", fmt.Sprintf("the composition doesn't have %s", lib)
		}
	}
	for _, lib := range t.Pass.PrivateVariants {
		if !slices.Contains(o.PrivateVariants, lib) {
			return "fail", fmt.Sprintf("the lock doesn't pin %s to a private map's variant", lib)
		}
	}
	if t.Pass.Executable != "" && o.Executable != t.Pass.Executable {
		return "fail", fmt.Sprintf("the manifest's executable is %q, want %s", o.Executable, t.Pass.Executable)
	}
	for _, lib := range t.Pass.AbsentLibraries {
		if slices.Contains(o.Libraries, lib) {
			return "fail", fmt.Sprintf("the composition still has %s", lib)
		}
	}
	if t.Pass.MapRelease == "newest" && o.MapRelease != o.NewestRelease {
		return "fail", fmt.Sprintf("the lock records map release %q, want the newest, %s", o.MapRelease, o.NewestRelease)
	}
	return "pass", ""
}

// mapMeasure is what ci/cmd/watch -measure writes.
type mapMeasure struct {
	Freshness struct {
		Libraries, Fresh int
		Share            float64
	} `json:"freshness"`
	Evidence struct {
		Pieces, Current int
		Share           float64
	} `json:"evidence"`
}

// Targets of the four measures (ADR-0063).
const (
	testbedTarget    = 15 * time.Minute
	successTarget    = 0.9
	freshnessTarget  = 0.9
	evidenceTarget   = 0.95
	ejectTarget      = 1.0
	testbedStartTask = "testbed-start"
	explainTarget    = 5 * time.Minute
	explainTask      = "testbed-explain"
)

// measures computes the four v1 measures from a run's task results, the
// vcpkg binary cache's state, the eject measure, and the map's measures
// when given. It is a pure function.
func measures(tasks []TaskResult, cache string, eject *EjectMeasure, fresh *mapMeasure) Measures {
	var m Measures
	var passed, graded int
	for _, t := range tasks {
		if t.ID == explainTask && t.Status != "skipped" {
			m.ExplainEngine = &Duration{Seconds: t.DurationSec, Met: t.Status == "pass" && t.DurationSec <= explainTarget.Seconds()}
		}
		if t.ID == testbedStartTask && t.Status != "skipped" {
			m.RequestToTestbed = &Timing{Seconds: t.DurationSec, Cache: cache,
				Met: t.Status == "pass" && cache == "warm" && t.DurationSec <= testbedTarget.Seconds()}
		}
		switch t.Status {
		case "pass":
			passed++
			graded++
		case "fail":
			graded++
		}
	}
	if graded > 0 {
		m.FirstAttemptSuccess = share(passed, graded, successTarget)
	}
	if fresh != nil {
		f := Freshness{
			Libraries: *share(fresh.Freshness.Fresh, fresh.Freshness.Libraries, freshnessTarget),
			Evidence:  *share(fresh.Evidence.Current, fresh.Evidence.Pieces, evidenceTarget),
		}
		f.Met = f.Libraries.Met && f.Evidence.Met
		m.Freshness = &f
	}
	if eject != nil {
		m.Eject = share(eject.Built, eject.Ejected, ejectTarget)
	}
	return m
}

func share(of, out int, target float64) *Share {
	s := &Share{Of: of, Out: out, Target: target}
	if out > 0 {
		s.Share = float64(of) / float64(out)
	}
	s.Met = out > 0 && s.Share >= target
	return s
}

// summary is the measures, one line each, for the run's output.
func (m Measures) summary() string {
	var b strings.Builder
	met := func(ok bool) string {
		if ok {
			return "met"
		}
		return "not met"
	}
	if t := m.RequestToTestbed; t != nil {
		fmt.Fprintf(&b, "measure 1, request to running testbed: %.0fs with a %s cache (target %.0fs warm): %s\n", t.Seconds, t.Cache, testbedTarget.Seconds(), met(t.Met))
	}
	if s := m.FirstAttemptSuccess; s != nil {
		fmt.Fprintf(&b, "measure 2, first-attempt success: %d of %d tasks (%.0f%%, target %.0f%%): %s\n", s.Of, s.Out, s.Share*100, s.Target*100, met(s.Met))
	}
	if f := m.Freshness; f != nil {
		fmt.Fprintf(&b, "measure 3, freshness: %d of %d libraries (%.0f%%, target %.0f%%) and %d of %d pieces of evidence current (%.0f%%, target %.0f%%): %s\n",
			f.Libraries.Of, f.Libraries.Out, f.Libraries.Share*100, f.Libraries.Target*100, f.Evidence.Of, f.Evidence.Out, f.Evidence.Share*100, f.Evidence.Target*100, met(f.Met))
	}
	if s := m.Eject; s != nil {
		fmt.Fprintf(&b, "measure 4, eject: %d of %d (%.0f%%, target %.0f%%): %s\n", s.Of, s.Out, s.Share*100, s.Target*100, met(s.Met))
	}
	if d := m.ExplainEngine; d != nil {
		fmt.Fprintf(&b, "measure 5, explaining the engine: %.0fs (target %.0fs): %s\n", d.Seconds, explainTarget.Seconds(), met(d.Met))
	}
	return b.String()
}

// explainOutcome reads what an explain task is graded against: the
// session's answer, each library in the lock with its name (from automap
// audit, which reads the lock and map without building), and the
// manifest's pairings.
func explainOutcome(repo, automap string, env []string, answer string) (outcome, error) {
	o := outcome{Answer: answer, Names: map[string]string{}}
	audit := exec.Command(automap, "audit", "--json")
	audit.Dir, audit.Env = repo, env
	out, _ := audit.Output()
	var result struct {
		Entries []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"entries"`
	}
	json.Unmarshal(out, &result)
	for _, e := range result.Entries {
		o.Names[e.ID] = e.Name
	}
	if len(o.Names) == 0 {
		return o, fmt.Errorf("automap audit listed no libraries: %s", out)
	}
	var manifest struct {
		Glue struct {
			Pairings map[string]any `json:"pairings"`
		} `json:"glue"`
	}
	if raw, err := os.ReadFile(filepath.Join(repo, "automap.manifest.json")); err == nil {
		json.Unmarshal(raw, &manifest)
	}
	for key := range manifest.Glue.Pairings {
		if a, b, ok := strings.Cut(key, "/"); ok {
			o.Pairings = append(o.Pairings, [2]string{a, b})
		}
	}
	slices.SortFunc(o.Pairings, func(x, y [2]string) int { return strings.Compare(x[0]+"/"+x[1], y[0]+"/"+y[1]) })
	return o, nil
}

// gradeExplanation judges an explain task's answer: it names every
// library, by its id or its name, and each pairing's two libraries on one
// line. Names are compared on letters and digits alone, ignoring case. It
// is a pure function.
func gradeExplanation(o outcome) (status, reason string) {
	squash := func(s string) string {
		var b strings.Builder
		for _, r := range strings.ToLower(s) {
			if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
				b.WriteRune(r)
			}
		}
		return b.String()
	}
	names := func(text, lib string) bool {
		t := squash(text)
		return strings.Contains(t, squash(lib)) || o.Names[lib] != "" && strings.Contains(t, squash(o.Names[lib]))
	}
	libs := make([]string, 0, len(o.Names))
	for lib := range o.Names {
		libs = append(libs, lib)
	}
	slices.Sort(libs)
	for _, lib := range libs {
		if !names(o.Answer, lib) {
			return "fail", "the answer doesn't name " + lib
		}
	}
	for _, p := range o.Pairings {
		if !slices.ContainsFunc(strings.Split(o.Answer, "\n"), func(line string) bool { return names(line, p[0]) && names(line, p[1]) }) {
			return "fail", fmt.Sprintf("no line of the answer names %s and %s together, as their pairing does", p[0], p[1])
		}
	}
	return "pass", ""
}
