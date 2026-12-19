package main

import (
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"

	sqlite3 "github.com/mattn/go-sqlite3"
)

// The README ends with what the server runs. Four of those versions are
// also set by something in this repo, and a comment saying "keep these in
// step" is easy to pass over, so Test_ReadmeVersions compares each:
//
//	Go          the workflow's GO_VERSION, which CI tests on
//	tintin++    the version the workflow says TINTIN_COMMIT is, and in CI
//	            the tt++ built from that commit
//	go-sqlite3  go.mod
//	SQLite      the library go-sqlite3 compiled into this test
//
// Debian and the sqlite3 CLI are the server's own. Nothing here can check
// them, so read them on the server when the line is updated. Go's patch
// level is left out of the line for the same reason: it goes up with each
// point release, about one a month, and only the server knows which one it
// is on.
var readmeVersions = regexp.MustCompile(`^Currently running on Debian \d+, ` +
	`Tintin\+\+ ([\d.]+), and Go (\d+\.\d+), with SQLite ([\d.]+) built ` +
	`into gobot \(mattn/go-sqlite3 (v[\d.]+)\) and the sqlite3 [\d.]+ CLI `)

func Test_ReadmeVersions(t *testing.T) {
	readme := strings.TrimSpace(repoFile(t, "README.md"))
	line := readme[strings.LastIndex(readme, "\n")+1:]
	m := readmeVersions.FindStringSubmatch(line)
	if m == nil {
		if regexp.MustCompile(`\bGo \d+\.\d+\.\d`).MatchString(line) {
			t.Error("README.md gives Go's version with a patch level, which " +
				"nothing here can check: write it as the workflow's " +
				"GO_VERSION has it, such as 1.27")
		}
		t.Fatalf("README.md's last line isn't the list of what the server "+
			"runs, as this test reads it:\n  %s\nwant a line like\n  %s",
			line, readmeVersions)
	}
	tintin, goVersion, sqlite, driver := m[1], m[2], m[3], m[4]

	ci := repoFile(t, ".github/workflows/ci.yml")
	if want := inFile(t, ci, "ci.yml's GO_VERSION",
		`(?m)^ +GO_VERSION: '(\d+\.\d+)\.x'$`); goVersion != want {
		t.Errorf("README.md says the server runs Go %s, and CI tests on "+
			"Go %s (GO_VERSION in ci.yml)", goVersion, want)
	}
	if want := inFile(t, ci, "ci.yml's comment on TINTIN_COMMIT",
		`(?m)^ +# tintin\+\+ ([\d.]+), by the commit its tag points to`); tintin != want {
		t.Errorf("README.md says the server runs Tintin++ %s, and ci.yml "+
			"says TINTIN_COMMIT is tintin++ %s", tintin, want)
	}
	if want := inFile(t, repoFile(t, "go.mod"), "go.mod's go-sqlite3",
		`(?m)^(?:require)?\s+github\.com/mattn/go-sqlite3 (v[\d.]+)$`); driver != want {
		t.Errorf("README.md says go-sqlite3 %s, and go.mod requires %s",
			driver, want)
	}
	if built, _, _ := sqlite3.Version(); sqlite != built {
		t.Errorf("README.md says SQLite %s is built into gobot, and "+
			"go-sqlite3 %s compiles in SQLite %s", sqlite, driver, built)
	}

	// In CI the tt++ on the PATH is the one built from TINTIN_COMMIT, so its
	// own version says what that commit is. Anywhere else tt++ is whatever
	// is installed, and Test_Tintin takes any from 2.02.20 on.
	if os.Getenv("GITHUB_ACTIONS") != "true" {
		return
	}
	tt, err := exec.LookPath("tt++")
	if err != nil {
		t.Fatalf("CI builds tt++ from TINTIN_COMMIT, and it isn't on the PATH: %v", err)
	}
	out, _ := exec.Command(tt, "-V").CombinedOutput() // prints the version, then exits 1
	if got := inFile(t, string(out), "tt++ -V", `TinTin\+\+ ([\d.]+)`); tintin != got {
		t.Errorf("README.md says the server runs Tintin++ %s, and the "+
			"tt++ CI built from TINTIN_COMMIT is %s", tintin, got)
	}
}

// repoFile is a file of the checkout, with any carriage returns taken out.
func repoFile(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(name)
	chkErr(t, err)
	return strings.ReplaceAll(string(b), "\r", "")
}

// inFile is what pattern's one group matches in text. The test stops if it
// matches nothing: what stands for the thing this test compares is gone.
func inFile(t *testing.T, text, what, pattern string) string {
	t.Helper()
	m := regexp.MustCompile(pattern).FindStringSubmatch(text)
	if m == nil {
		t.Fatalf("can't find %s (%s)", what, pattern)
	}
	return m[1]
}
