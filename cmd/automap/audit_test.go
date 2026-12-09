package main_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zach/automap/internal/clitest"
)

// auditedRepo is the fixture testbed as start wrote it, with evidence from
// a Linux run and the build tree verify left there: vcpkg installed each
// library's port with its copyright file, a port the libraries depend on,
// and vcpkg's own helper port.
func auditedRepo(t *testing.T) *clitest.Repo {
	t.Helper()
	repo := fixtureRepo(t)
	repo.Automap(t, startTestbed...).ExpectExit(t, 0)
	repo.WriteFile(t, "evidence/linux-x64-clang.json", `{"predicate": {"conditions": {"compiler": "Ubuntu clang version 21.1.8"}}}`)
	share := "build/automap/linux-x64-clang/vcpkg_installed/x64-linux/share/"
	repo.WriteFile(t, share+"stub-window/copyright", "Stub Window license text.\n")
	repo.WriteFile(t, share+"stub-ui/copyright", "Stub UI license text.\n")
	repo.WriteFile(t, share+"zlib/copyright", "zlib license text.\n")
	repo.WriteFile(t, share+"vcpkg-cmake/copyright", "vcpkg-cmake license text.\n")
	return repo
}

// audit lists what the composition ships and writes its third-party
// notices from the build tree (ADR-0086).
func TestAuditReportsTheCompositionAndWritesItsNotices(t *testing.T) {
	repo := auditedRepo(t)

	run := repo.Automap(t, "audit", "--platform", "linux-x64-clang", "--map", "map", "--json")

	run.ExpectExit(t, 0)
	run.ExpectGolden(t, "audit-testbed")
}

// A library whose port left no copyright file has its license expression
// in the notices, and a warning.
func TestAuditWarnsOfALibraryWithNoLicenseText(t *testing.T) {
	repo := auditedRepo(t)
	os.Remove(filepath.Join(repo.Dir, "build/automap/linux-x64-clang/vcpkg_installed/x64-linux/share/stub-ui/copyright"))

	run := repo.Automap(t, "audit", "--platform", "linux-x64-clang", "--map", "map", "--json")

	run.ExpectExit(t, 0)
	if len(run.Result.Warnings) != 1 || run.Result.Warnings[0].Code != "LICENSE_TEXT_MISSING(stub-ui)" {
		t.Errorf("warnings = %+v, want LICENSE_TEXT_MISSING(stub-ui)", run.Result.Warnings)
	}
}

// Without a build tree there are no license texts: audit still reports the
// libraries, writes nothing, and says which command makes one.
func TestAuditWithoutABuildTreeReportsAndFails(t *testing.T) {
	repo := fixtureRepo(t)
	repo.Automap(t, startTestbed...).ExpectExit(t, 0)

	run := repo.Automap(t, "audit", "--platform", "linux-x64-clang", "--map", "map", "--json")

	run.ExpectExit(t, 1)
	run.ExpectFailure(t, "NOT_BUILT(linux-x64-clang)", "automap verify --platform linux-x64-clang")
	run.ExpectUnchanged(t)
	if len(run.Result.Entries) != 2 {
		t.Errorf("entries = %d, want one for each of the testbed's two libraries", len(run.Result.Entries))
	}
}

func TestAuditOutsideACompositionFails(t *testing.T) {
	run := fixtureRepo(t).Automap(t, "audit", "--map", "map", "--json")

	run.ExpectExit(t, 2)
	run.ExpectFailure(t, "NO_MANIFEST", "automap start")
}

// After a real verify, the notices hold the copyright files vcpkg
// installed for each library's port.
func TestAuditAfterVerifyTakesVcpkgsLicenseTexts(t *testing.T) {
	repo := buildableRepo(t)
	repo.Automap(t, "start", "--with", "stub-window", "--with", "stub-ui", "--map", "map", "--json").ExpectExit(t, 0)

	run := repo.Automap(t, "audit", "--map", "map", "--json")

	run.ExpectExit(t, 0)
	notices := clitest.Read(t, repo, "THIRD_PARTY_NOTICES.md")
	for _, section := range []string{"## Stub UI 1.0.0", "## Stub Window 1.0.0"} {
		if !strings.Contains(notices, section) {
			t.Errorf("the notices have no section %q:\n%s", section, notices)
		}
	}
	if len(run.Result.Warnings) != 0 {
		t.Errorf("warnings = %+v, want none: every stub port installs a copyright file", run.Result.Warnings)
	}
}
