package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-zpkg/artifact"
)

// writeRecipe puts a pantry recipe whose build needs the given projects.
func writeRecipe(t *testing.T, root, proj string, buildDeps ...string) {
	t.Helper()
	dir := filepath.Join(root, "projects", filepath.FromSlash(proj))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	b.WriteString("distributable:\n  url: https://example.com/x.tar.gz\nversions:\n  - 1.0.0\n")
	if len(buildDeps) > 0 {
		b.WriteString("build:\n  dependencies:\n")
		for _, d := range buildDeps {
			b.WriteString("    " + d + ": '*'\n")
		}
		b.WriteString("  script: make\n")
	}
	if err := os.WriteFile(filepath.Join(dir, "package.yml"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

func pins(kv ...string) []artifact.LockPin {
	var out []artifact.LockPin
	for i := 0; i < len(kv); i += 2 {
		out = append(out, artifact.LockPin{Project: kv[i], Version: kv[i+1]})
	}
	return out
}

func TestLockProblems(t *testing.T) {
	pantryDir := t.TempDir()
	writeRecipe(t, pantryDir, "gnu.org/gawk")
	writeRecipe(t, pantryDir, "kernel.org/linux-headers", "rsync.samba.org")
	writeRecipe(t, pantryDir, "llvm.org", "cmake.org")
	writeRecipe(t, pantryDir, "rsync.samba.org")
	writeRecipe(t, pantryDir, "cmake.org")
	dirs := recipeDirs{pantry: pantryDir}
	sources := []toolchainSource{{"zpkb's base toolchain", []string{"gnu.org/gawk~5.3"}}}

	cases := []struct {
		name string
		pins []artifact.LockPin
		want []string // substrings, one per refusal line group; nil = accepted
	}{
		{
			// The lock of go-zpkg/packages#600, in miniature: seed pass 2d,
			// run 49820948507, 44 of 44.
			name: "the lock of #600",
			pins: pins("gnu.org/gawk", "5.4.2", "kernel.org/linux-headers", "7.2.15", "llvm.org", "23.1.8"),
			want: []string{
				"gnu.org/gawk is pinned to 5.4.2",
				"kernel.org/linux-headers 7.2.15 has a build dependency on rsync.samba.org",
				"llvm.org 23.1.8 has a build dependency on cmake.org",
			},
		},
		{
			name: "the regenerated lock",
			pins: pins("gnu.org/gawk", "5.3.2", "kernel.org/linux-headers", "7.2.15", "llvm.org", "23.1.8",
				"rsync.samba.org", "3.5.2", "cmake.org", "4.5.1"),
		},
		{
			name: "only the constraint is wrong",
			pins: pins("gnu.org/gawk", "5.4.2"),
			want: []string{"gnu.org/gawk is pinned to 5.4.2"},
		},
		{
			name: "only a build dependency is missing",
			pins: pins("gnu.org/gawk", "5.3.2", "llvm.org", "23.1.8"),
			want: []string{"llvm.org 23.1.8 has a build dependency on cmake.org"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := lockProblems(artifact.Lock{Platform: "linux/x86-64", Pins: tc.pins}, sources, dirs)
			if err != nil {
				t.Fatal(err)
			}
			joined := strings.Join(got, "\n")
			if len(tc.want) == 0 && len(got) != 0 {
				t.Fatalf("a good lock was refused:\n%s", joined)
			}
			for _, w := range tc.want {
				if !strings.Contains(joined, w) {
					t.Errorf("missing refusal %q in:\n%s", w, joined)
				}
			}
			if len(tc.want) > 0 && len(got) != len(tc.want) {
				t.Errorf("got %d refusals, want %d:\n%s", len(got), len(tc.want), joined)
			}
		})
	}
}

func TestLockProblemsRefusesEmptyAndUnreadable(t *testing.T) {
	dirs := recipeDirs{pantry: t.TempDir()}
	if _, err := lockProblems(artifact.Lock{}, nil, dirs); err == nil {
		t.Error("an empty lock was accepted")
	}
	// A pin whose recipe cannot be read is an error, not a pass: a gate that
	// skips what it cannot read reports zero.
	_, err := lockProblems(artifact.Lock{Platform: "linux/x86-64", Pins: pins("no.such/project", "1.0.0")}, nil, dirs)
	if err == nil {
		t.Error("a pin with no recipe was accepted")
	}
}

func TestCheckLockUnreadableFile(t *testing.T) {
	var out, errb bytes.Buffer
	if got := checkLock(filepath.Join(t.TempDir(), "absent.lock.hcl"), nil, recipeDirs{}, &out, &errb); got != 2 {
		t.Errorf("exit %d, want 2 (stderr %q)", got, errb.String())
	}
}

func writeLock(t *testing.T, pinLines ...string) string {
	t.Helper()
	body := "lockfile_version = 1\nplatform         = \"linux/x86-64\"\n\nlocked = {\n" +
		strings.Join(pinLines, "\n") + "\n}\n"
	p := filepath.Join(t.TempDir(), "x.lock.hcl")
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func pinLine(proj, ver string) string {
	return `  "` + proj + `" = { version = "` + ver + `", spec = "sha256:` + strings.Repeat("0", 64) + `", tag = "v` + ver + `" }`
}

func TestCheckLockFiles(t *testing.T) {
	pantryDir := t.TempDir()
	writeRecipe(t, pantryDir, "gnu.org/gawk")
	dirs := recipeDirs{pantry: pantryDir}
	sources := []toolchainSource{{"zpkb's base toolchain", []string{"gnu.org/gawk~5.3"}}}

	var out, errb bytes.Buffer
	if got := checkLock(writeLock(t, pinLine("gnu.org/gawk", "5.3.2")), sources, dirs, &out, &errb); got != 0 {
		t.Fatalf("a good lock: exit %d, stderr %q", got, errb.String())
	}
	if !strings.Contains(out.String(), "1 pin(s)") {
		t.Errorf("stdout %q does not say what was checked", out.String())
	}

	out.Reset()
	errb.Reset()
	if got := checkLock(writeLock(t, pinLine("gnu.org/gawk", "5.4.2")), sources, dirs, &out, &errb); got != 1 {
		t.Fatalf("the #600 gawk pin: exit %d, want 1", got)
	}
	if !strings.Contains(errb.String(), "gnu.org/gawk is pinned to 5.4.2") {
		t.Errorf("stderr %q does not name the pin", errb.String())
	}
	if out.Len() != 0 {
		t.Errorf("a refusal also printed success: %q", out.String())
	}

	// An unreadable file is a read error naming the file, not an empty lock.
	errb.Reset()
	if got := checkLock(filepath.Join(t.TempDir(), "absent"), sources, dirs, &out, &errb); got != 2 || strings.Contains(errb.String(), "pins nothing") {
		t.Errorf("absent lock: exit %d, stderr %q", got, errb.String())
	}

	// A lock the gate cannot judge (pin without a recipe) exits 2, not 0.
	errb.Reset()
	if got := checkLock(writeLock(t, pinLine("no.such/project", "1.0.0")), sources, dirs, &out, &errb); got != 2 {
		t.Errorf("unjudgeable lock: exit %d, stderr %q", got, errb.String())
	}
}

func TestLockProblemsRefusesUnreadableInputs(t *testing.T) {
	pantryDir := t.TempDir()
	writeRecipe(t, pantryDir, "gnu.org/gawk")
	l := artifact.Lock{Platform: "linux/x86-64", Pins: pins("gnu.org/gawk", "5.3.2")}

	// A toolchain entry with a constraint and no project.
	if _, err := lockProblems(l, []toolchainSource{{"bad list", []string{"~5.3"}}}, recipeDirs{pantry: pantryDir}); err == nil ||
		!strings.Contains(err.Error(), "bad list") {
		t.Errorf("a malformed toolchain entry: err %v", err)
	}
	// An overrides directory holding a file that does not parse.
	badOverrides := t.TempDir()
	if err := os.WriteFile(filepath.Join(badOverrides, "bad.hcl"), []byte("this is { not hcl ("), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := lockProblems(l, nil, recipeDirs{pantry: pantryDir, overrides: badOverrides}); err == nil {
		t.Error("an unreadable overrides directory was accepted")
	}
	// A pinned project with no recipe says so by name.
	_, err := lockProblems(artifact.Lock{Platform: "linux/x86-64", Pins: pins("no.such/project", "1.0.0")}, nil, recipeDirs{pantry: pantryDir})
	if err == nil || !strings.Contains(err.Error(), "no.such/project") {
		t.Errorf("a pin with no recipe: err %v", err)
	}
}

// main() with --lock: the lock's verdict and the order's are one exit status,
// the worse of the two, and the overrides directory is read.
func TestMainChecksTheLock(t *testing.T) {
	oldArgs, oldExit := os.Args, osExit
	t.Cleanup(func() { os.Args, osExit = oldArgs, oldExit })
	var got int
	osExit = func(c int) { got = c }

	pantryDir := t.TempDir()
	writeRecipe(t, pantryDir, "gnu.org/gawk")
	writeRecipe(t, pantryDir, "perl.org")
	order := writeOrder(t, "gnu.org/gawk@~5.3\nperl.org@~5.44\n")
	run := func(lock string) int {
		os.Args = []string{"seedpins", "--order", order, "--builder-toolchain", "",
			"--lock", lock, "--pantry", pantryDir, "--overrides", t.TempDir()}
		main()
		return got
	}
	if c := run(writeLock(t, pinLine("gnu.org/gawk", "5.3.2"), pinLine("perl.org", "5.44.0"))); c != 0 {
		t.Errorf("a good lock exited %d", c)
	}
	if c := run(writeLock(t, pinLine("gnu.org/gawk", "5.4.2"), pinLine("perl.org", "5.44.0"))); c != 1 {
		t.Errorf("the #600 lock exited %d, want 1", c)
	}
}

// writeRecipeYAML puts a pantry recipe with a body of the test's own.
func writeRecipeYAML(t *testing.T, root, proj, body string) {
	t.Helper()
	dir := filepath.Join(root, "projects", filepath.FromSlash(proj))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "package.yml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

const recipeHead = "distributable:\n  url: https://example.com/x.tar.gz\nversions:\n  - 1.0.0\n"

// go-zpkg-packages#601: a lock that pinned zlib.net 1.4 beside python.org, whose
// recipe asks for =1.3.1, and cmake 4.5.1 beside libcxx.llvm.org, which builds
// with cmake <3.29. Presence of the pin was all the gate read.
func TestLockProblemsJudgesTheVersionsNotJustThePresence(t *testing.T) {
	pantryDir := t.TempDir()
	writeRecipeYAML(t, pantryDir, "python.org", recipeHead+"dependencies:\n  zlib.net: '=1.3.1'\nbuild:\n  script: make\n")
	writeRecipeYAML(t, pantryDir, "libcxx.llvm.org", recipeHead+"build:\n  dependencies:\n    cmake.org: '>=3<3.29'\n  script: make\n")
	writeRecipeYAML(t, pantryDir, "scoped.org", recipeHead+"build:\n  dependencies:\n    darwin:\n      cmake.org: '>=3<3.29'\n  script: make\n")
	writeRecipe(t, pantryDir, "zlib.net")
	writeRecipe(t, pantryDir, "cmake.org")
	dirs := recipeDirs{pantry: pantryDir}
	lock := func(kv ...string) []string {
		got, err := lockProblems(artifact.Lock{Platform: "linux/x86-64", Pins: pins(kv...)}, nil, dirs)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	got := strings.Join(lock("python.org", "3.15.3", "zlib.net", "1.4", "libcxx.llvm.org", "23.1.8", "cmake.org", "4.5.1"), "\n")
	for _, w := range []string{
		`python.org 3.15.3: runtime dependency zlib.net "=1.3.1" is not satisfied by the pinned 1.4`,
		`libcxx.llvm.org 23.1.8: build dependency cmake.org ">=3<3.29" is not satisfied by the pinned 4.5.1`,
	} {
		if !strings.Contains(got, w) {
			t.Errorf("missing %q in:\n%s", w, got)
		}
	}
	if g := lock("python.org", "3.15.3", "zlib.net", "1.3.1", "libcxx.llvm.org", "23.1.8", "cmake.org", "3.28.0"); len(g) != 0 {
		t.Errorf("a satisfied lock was refused: %v", g)
	}
	// "cannot compare" must not read as "holds".
	if g := lock("python.org", "3.15.3", "zlib.net", ""); len(g) != 1 {
		t.Errorf("an unparseable pin: %v", g)
	}
	// A constraint scoped to darwin does not bind a linux lock.
	if g := lock("scoped.org", "1.0.0", "cmake.org", "4.5.1"); len(g) != 0 {
		t.Errorf("a darwin-only constraint refused a linux lock: %v", g)
	}
}

// A recipe that names itself (a bootstrap compiler that builds with its own
// previous release) is not asked for a second pin of itself.
func TestLockProblemsIgnoresARecipeNamingItself(t *testing.T) {
	pantryDir := t.TempDir()
	writeRecipeYAML(t, pantryDir, "self.org", recipeHead+"build:\n  dependencies:\n    self.org: '<1'\n  script: make\n")
	got, err := lockProblems(artifact.Lock{Platform: "linux/x86-64", Pins: pins("self.org", "1.0.0")}, nil, recipeDirs{pantry: pantryDir})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("a self-naming recipe was refused: %v", got)
	}
}

// The python.org shape of #601: a standalone OVERLAY recipe (package.hcl) is
// the recipe, and the pantry's own python.org, which asks for nothing, is not
// consulted. The constraint that failed the lock lives only in the overlay.
func TestLockProblemsReadsAStandaloneOverlayRecipe(t *testing.T) {
	pantryDir, overlayDir := t.TempDir(), t.TempDir()
	writeRecipeYAML(t, pantryDir, "python.org", recipeHead+"build:\n  script: make\n")
	writeRecipe(t, pantryDir, "zlib.net")
	dir := filepath.Join(overlayDir, "projects", "python.org")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	hcl := `summary   = "Python"
license   = "Python-2.0"
platforms = ["linux"]
dependencies = {
  "zlib.net" = "=1.3.1"
}
versions {
  github = "python/cpython/tags"
}
distributable {
  url = "https://example.com/Python-{{version.raw}}.tar.xz"
}
build {
  script = "make"
}
`
	if err := os.WriteFile(filepath.Join(dir, "package.hcl"), []byte(hcl), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := lockProblems(artifact.Lock{Platform: "linux/x86-64", Pins: pins("python.org", "3.15.3", "zlib.net", "1.4")}, nil, recipeDirs{pantry: pantryDir, overlay: overlayDir})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !strings.Contains(got[0], `runtime dependency zlib.net "=1.3.1" is not satisfied by the pinned 1.4`) {
		t.Errorf("the overlay's constraint was not read: %v", got)
	}
}

// A toolchain member the lock leaves out is a refusal: a pass injects it into
// every build.
func TestLockProblemsRefusesAnUnpinnedToolchainMember(t *testing.T) {
	pantryDir := t.TempDir()
	writeRecipe(t, pantryDir, "gnu.org/gawk")
	sources := []toolchainSource{{"zpkb's base toolchain", []string{"gnu.org/gawk~5.3", "perl.org~5.44"}}}
	got, err := lockProblems(artifact.Lock{Platform: "linux/x86-64", Pins: pins("gnu.org/gawk", "5.3.2")}, sources, recipeDirs{pantry: pantryDir})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !strings.Contains(got[0], "perl.org is not pinned") {
		t.Errorf("an unpinned toolchain member: %v", got)
	}
}

// A constraint check that cannot judge (unreadable pinned version, constraint
// outside the grammar) is a refusal naming the source and the project, never a
// pass (zpkb's VersionConstraintHolds fails closed).
func TestLockProblemsRefusesWhatTheConstraintCheckCannotJudge(t *testing.T) {
	pantryDir := t.TempDir()
	writeRecipe(t, pantryDir, "gnu.org/gawk")
	dirs := recipeDirs{pantry: pantryDir}
	for name, c := range map[string]struct {
		ver  string
		spec string
	}{
		"unreadable pinned version":  {"not-a-version", "gnu.org/gawk~5.3"},
		"constraint outside grammar": {"5.3.2", "gnu.org/gawk~5.x.y!"},
	} {
		l := artifact.Lock{Platform: "linux/x86-64", Pins: pins("gnu.org/gawk", c.ver)}
		_, err := lockProblems(l, []toolchainSource{{"judge list", []string{c.spec}}}, dirs)
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		if !strings.Contains(err.Error(), "judge list") || !strings.Contains(err.Error(), "gnu.org/gawk") {
			t.Errorf("%s: error %q names neither the source nor the project", name, err)
		}
	}
}
