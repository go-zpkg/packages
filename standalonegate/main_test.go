package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestMain lets the test binary stand in for zpkb: with the variable set it
// prints a summary line (and the arguments it was given) and exits.
func TestMain(m *testing.M) {
	if s := os.Getenv("STANDALONEGATE_FAKE_ZPKB"); s != "" {
		os.Stdout.WriteString(s + "\n")
		if os.Getenv("STANDALONEGATE_FAKE_ARGS") != "" {
			os.Stderr.WriteString("args: " + strings.Join(os.Args[1:], " ") + "\n")
		}
		if os.Getenv("STANDALONEGATE_FAKE_SKIP") != "" {
			os.Stderr.WriteString("closure: skip " + os.Getenv("STANDALONEGATE_FAKE_SKIP") + ": recipe cannot be loaded\n")
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestRealRunnerAndMain(t *testing.T) {
	t.Setenv("STANDALONEGATE_FAKE_ZPKB", strings.TrimSpace(summary("100", "100", "0", "0")))
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	d := t.TempDir()
	base := []string{"--zpkb", self, "--pass1", "../seed/pass1-recipes.txt",
		"--lock", "../locks/seed-pass2.lock.hcl", "--pantry", d, "--overlay", d, "--platform", "linux/x86-64", "--platform", "darwin/aarch64"}
	for _, extra := range [][]string{nil, {"--overrides", d}} {
		var out, errb bytes.Buffer
		if code := run(append(append([]string{}, base...), extra...), &out, &errb); code != 0 {
			t.Fatalf("exit %d: %s", code, errb.String())
		}
		if !strings.Contains(out.String(), "100% standalone for linux/x86-64, darwin/aarch64") {
			t.Errorf("stdout %q", out.String())
		}
	}
	// a zpkb that exits 0 with a clean summary but skips a project is refused, end to end
	t.Setenv("STANDALONEGATE_FAKE_SKIP", "git-scm.org")
	var sout, serr bytes.Buffer
	if code := run(base, &sout, &serr); code != exitRefused || !strings.Contains(serr.String(), "BOOTSTRAP-CLOSURE-SKIPPED") || !strings.Contains(serr.String(), "git-scm.org") {
		t.Errorf("skip not refused: exit %d, %s", code, serr.String())
	}
	t.Setenv("STANDALONEGATE_FAKE_SKIP", "")
	t.Setenv("STANDALONEGATE_FAKE_ARGS", "1")
	// the real runner passes the flags zpkb needs, overrides only when given
	stdout, stderr, err := execRunner(self, "P", "O", "V")("linux/aarch64", []string{"a", "b"})
	if err != nil || !strings.Contains(stdout, "closure:") ||
		!strings.Contains(stderr, "closure --build --require-standalone --platform linux/aarch64 --recipe-dir P --overlay O --overrides V a b") {
		t.Errorf("%v %q %q", err, stdout, stderr)
	}
	if _, stderr, _ = execRunner(self, "P", "O", "")("p", []string{"a"}); strings.Contains(stderr, "--overrides") {
		t.Errorf("empty overrides was passed: %q", stderr)
	}

	var code int
	saved, savedArgs := osExit, os.Args
	defer func() { osExit, os.Args = saved, savedArgs }()
	osExit = func(c int) { code = c }
	os.Args = []string{"standalonegate"}
	main()
	if code != 1 {
		t.Errorf("main without flags: exit %d", code)
	}
}

func summary(n, s, f, a string) string {
	return "closure: " + n + " project(s); " + s + " standalone in the overlay, " + f + " fragment(s), " + a + " absent from it\n"
}

func fake(out, errOut string, err error) closureRunner {
	return func(string, []string) (string, string, error) { return out, errOut, err }
}

func TestJudgeSet(t *testing.T) {
	names := []string{"curl.se", "gnu.org/make@~4"}
	cases := []struct {
		name string
		run  closureRunner
		want string // substring of the refusal, "" = pass
	}{
		{"pass", fake(summary("56", "56", "0", "0"), "", nil), ""},
		{"fragment", fake(summary("56", "55", "1", "0"), "", nil), "BOOTSTRAP-NOT-STANDALONE"},
		{"absent", fake(summary("56", "55", "0", "1"), "", nil), "BOOTSTRAP-NOT-STANDALONE"},
		{"standalone short", fake(summary("56", "50", "0", "0"), "", nil), "BOOTSTRAP-NOT-STANDALONE"},
		{"zero projects", fake(summary("0", "0", "0", "0"), "", nil), "BOOTSTRAP-CLOSURE-EMPTY"},
		{"closure smaller than list", fake(summary("1", "1", "0", "0"), "", nil), "BOOTSTRAP-CLOSURE-SHORT"},
		{"unparsable", fake("hello\n", "", nil), "BOOTSTRAP-OUTPUT-UNPARSABLE"},
		{"empty output", fake("", "", nil), "BOOTSTRAP-OUTPUT-UNPARSABLE"},
		{"two lines", fake(summary("56", "56", "0", "0")+summary("56", "56", "0", "0"), "", nil), "BOOTSTRAP-OUTPUT-UNPARSABLE"},
		{"skip warning with a clean summary", fake(summary("56", "56", "0", "0"), "closure: skip git-scm.org: no recipe\n", nil), "BOOTSTRAP-CLOSURE-SKIPPED: zpkb wrote to stderr although it succeeded, so a project was not read and is missing from the counts: closure: skip git-scm.org"},
		{"other stderr line", fake(summary("56", "56", "0", "0"), "\n  something odd \n", nil), "BOOTSTRAP-STDERR-UNEXPECTED"},
		{"the constraint notice alone is clean", fake(summary("56", "56", "0", "0"), "closure: 3 root(s) carry a version constraint: a@=1 b@~2 c@=3 — applied when resolving the root itself (go-zpkg/bk#140)\n", nil), ""},
		{"the constraint notice does not hide a skip", fake(summary("56", "56", "0", "0"), "closure: 3 root(s) carry a version constraint: a@=1\nclosure: skip x.org: no recipe\n", nil), "BOOTSTRAP-CLOSURE-SKIPPED: zpkb wrote to stderr although it succeeded, so a project was not read and is missing from the counts: closure: skip x.org"},
		{"blank stderr is clean", fake(summary("56", "56", "0", "0"), " \n\n", nil), ""},
		{"zpkb fails", fake("", "boom", errors.New("exit status 1")), "BOOTSTRAP-ZPKB-FAILED"},
		{"zpkb fails but printed a clean line", fake(summary("56", "56", "0", "0"), "", errors.New("exit status 1")), "BOOTSTRAP-ZPKB-FAILED"},
	}
	for _, c := range cases {
		got := judgeSet("linux/x86-64", names, c.run)
		if c.want == "" && got != "" || c.want != "" && !strings.Contains(got, c.want) {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	if got := judgeSet("p", nil, fake(summary("56", "56", "0", "0"), "", nil)); !strings.Contains(got, "BOOTSTRAP-LIST-EMPTY") {
		t.Errorf("empty list: %q", got)
	}
}

const lockText = `lock {
  roots = ["curl.se@=8.24.0", "gnu.org/gawk@~5.3"]
}
`

func write(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestReadRecipeList(t *testing.T) {
	d := t.TempDir()
	got, err := readRecipeList(write(t, d, "a.txt", "# c\ncurl.se # x\n\ngnu.org/make go.dev\n"))
	if err != nil || strings.Join(got, ",") != "curl.se,gnu.org/make,go.dev" {
		t.Fatalf("%v %v", got, err)
	}
	if _, err := readRecipeList(write(t, d, "e.txt", "# only a comment\n")); err == nil {
		t.Error("an empty list must be refused")
	}
	if _, err := readRecipeList(filepath.Join(d, "missing")); err == nil {
		t.Error("a missing list must be refused")
	}
}

func TestRealLockHasRoots(t *testing.T) {
	roots, err := readLockRoots("../locks/seed-pass2.lock.hcl")
	if err != nil || len(roots) == 0 {
		t.Fatalf("%v %v", roots, err)
	}
	list, err := readRecipeList("../seed/pass1-recipes.txt")
	if err != nil || len(list) < 27 {
		t.Fatalf("%v %v", list, err)
	}
}

func TestCausesAreNamed(t *testing.T) {
	d := t.TempDir()
	if _, err := readRecipeList(filepath.Join(d, "missing")); err == nil || !strings.Contains(err.Error(), "cannot be read") {
		t.Errorf("missing list: %v", err)
	}
	if _, err := readLockRoots(filepath.Join(d, "missing")); err == nil || !strings.Contains(err.Error(), "cannot be read") {
		t.Errorf("missing lock: %v", err)
	}
	real, err := os.ReadFile("../locks/seed-pass2.lock.hcl")
	if err != nil {
		t.Fatal(err)
	}
	noRoots := regexp.MustCompile(`(?m)^(\s*)roots\s*=.*$`).ReplaceAllString(string(real), "${1}roots = []")
	if noRoots == string(real) {
		t.Fatal("the lock has no single-line roots to blank: adapt this test")
	}
	if _, err := readLockRoots(write(t, d, "noroots.hcl", noRoots)); err == nil || !strings.Contains(err.Error(), "no roots") {
		t.Errorf("lock without roots: %v", err)
	}
	for in, want := range map[string]string{"": "0 summary lines", summary("1", "1", "0", "0") + summary("1", "1", "0", "0"): "2 summary lines"} {
		if _, err := parseSplit(in); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("parseSplit(%q): %v, want %q", in, err, want)
		}
	}
	if _, err := parseSplit(summary("99999999999999999999", "1", "0", "0")); err == nil || !strings.Contains(err.Error(), "unreadable number") {
		t.Errorf("overflowing number: %v", err)
	}
	if s, err := parseSplit(summary("5", "4", "1", "0")); err != nil || s != (split{5, 4, 1, 0}) {
		t.Errorf("%v %v", s, err)
	}
	if clip("  \n") != "" || clip("boom") != "\nboom" {
		t.Errorf("clip: %q %q", clip("  \n"), clip("boom"))
	}
	if got := clip(strings.Repeat("x", 3000)); len(got) != 1+2000+3 || !strings.HasSuffix(got, "...") {
		t.Errorf("clip does not truncate: %d", len(got))
	}
}

func TestJudgeAllFailsClosed(t *testing.T) {
	d := t.TempDir()
	pass1 := write(t, d, "p1.txt", "curl.se\n")
	empty := write(t, d, "p0.txt", "# nothing\n")
	good := fake(summary("100", "100", "0", "0"), "", nil)
	lock := "../locks/seed-pass2.lock.hcl"

	if p := judgeAll(pass1, lock, []string{"a", "b"}, good); len(p) != 0 {
		t.Errorf("clean run refused: %v", p)
	}
	if p := judgeAll(empty, lock, []string{"a"}, good); len(p) != 1 || !strings.Contains(p[0], "BOOTSTRAP-LIST-UNREAD") {
		t.Errorf("empty pass-1 list: %v", p)
	}
	if p := judgeAll(pass1, filepath.Join(d, "nolock"), []string{"a"}, good); len(p) != 1 || !strings.Contains(p[0], "BOOTSTRAP-LIST-UNREAD") {
		t.Errorf("missing lock: %v", p)
	}
	if p := judgeAll(pass1, lock, nil, good); len(p) != 1 || !strings.Contains(p[0], "BOOTSTRAP-NO-PLATFORM") {
		t.Errorf("no platform: %v", p)
	}
	// two sets x two platforms, all dirty -> four refusals, each naming set and platform
	bad := fake(summary("100", "99", "1", "0"), "", nil)
	p := judgeAll(pass1, lock, []string{"a", "b"}, bad)
	if len(p) != 4 {
		t.Fatalf("want 4 refusals, got %v", p)
	}
	if !strings.Contains(p[0], "pass 1") || !strings.Contains(p[0], " on a:") {
		t.Errorf("refusal does not name set and platform: %q", p[0])
	}
}

func TestCommand(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run(nil, &out, &errb); code != 1 {
		t.Errorf("missing flags: exit %d", code)
	}
	out.Reset()
	errb.Reset()
	d := t.TempDir()
	// zpkb that does not exist: every set refused, exit 3.
	args := []string{"--zpkb", filepath.Join(d, "nozpkb"), "--pass1", "../seed/pass1-recipes.txt",
		"--lock", "../locks/seed-pass2.lock.hcl", "--pantry", d, "--overlay", d, "--platform", "linux/x86-64"}
	if code := run(args, &out, &errb); code != exitRefused {
		t.Errorf("exit %d, want %d; stderr %s", code, exitRefused, errb.String())
	}
	if !strings.Contains(errb.String(), "BOOTSTRAP-ZPKB-FAILED") {
		t.Errorf("cause not named: %s", errb.String())
	}
}

func TestPass1ListIsWired(t *testing.T) {
	b, err := os.ReadFile("../.github/workflows/ci.yml")
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"./standalonegate", "seed/pass1-recipes.txt", "locks/seed-pass2.lock.hcl"} {
		if !strings.Contains(string(b), w) {
			t.Errorf("ci.yml no longer runs the standalone gate: %q missing", w)
		}
	}
}
