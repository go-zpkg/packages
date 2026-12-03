package main

import (
	"bufio"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fake is a runCmd that answers closure and lint from a script and records
// every call.
type fake struct {
	calls [][]string

	closureOut  string
	closureErr  string
	closureCode int

	constraintsOut  string
	constraintsErr  string
	constraintsCode int

	lintOut  string
	lintErr  string
	lintCode int
}

func (f *fake) install(t *testing.T) {
	t.Helper()
	old := runCmd
	t.Cleanup(func() { runCmd = old })
	runCmd = func(name string, args ...string) (string, string, int) {
		f.calls = append(f.calls, append([]string{name}, args...))
		if args[0] == "closure" && args[1] == "--constraints=true" {
			return f.constraintsOut, f.constraintsErr, f.constraintsCode
		}
		if args[0] == "closure" {
			return f.closureOut, f.closureErr, f.closureCode
		}
		return f.lintOut, f.lintErr, f.lintCode
	}
}

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

// overlayWith writes projects/<p>/package.hcl for each name.
func overlayWith(t *testing.T, names ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, n := range names {
		p := filepath.Join(dir, "projects", n)
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(p, "package.hcl"), []byte("# "+n), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func args(overlay, work string, extra ...string) []string {
	return append([]string{"--zpkb", "zpkb", "--pantry", "pantry", "--overlay", overlay, "--work", work}, extra...)
}

func do(t *testing.T, a []string, e map[string]string) (int, string, string) {
	t.Helper()
	var so, se bytes.Buffer
	code := run(a, env(e), &so, &se)
	return code, so.String(), se.String()
}

func TestRefusesAClosureDependencyWithoutAPin(t *testing.T) {
	// The pass 1w shape: curl.se is requested, ca-certs is only in its closure.
	f := &fake{
		closureOut: "curl.se/ca-certs\nzlib.net\ncurl.se\n",
		lintOut:    "2 recipe(s) read\n",
		lintErr:    "  curl.se/ca-certs: newest resolved version is 2026.12.03: sha256 is pinned for 2026.11.05 but not for 2026.12.03\n",
		lintCode:   1,
	}
	f.install(t)
	ov := overlayWith(t, "curl.se/ca-certs", "curl.se")
	work := filepath.Join(t.TempDir(), "w")
	code, so, se := do(t, args(ov, work), map[string]string{"IN_RECIPES": "curl.se"})
	if code != 1 {
		t.Fatalf("code %d, want 1; stderr %s", code, se)
	}
	if !strings.Contains(se, "curl.se/ca-certs") || !strings.Contains(se, "REFUSED") || !strings.Contains(so, "2 recipe(s) read") {
		t.Fatalf("the refusal must list what lint listed:\nstdout %s\nstderr %s", so, se)
	}
	// the closure is walked in the pantry+overlay, and lint reads only the
	// staged overlay recipes of the closure.
	if got := strings.Join(f.calls[0], " "); !strings.Contains(got, "closure --recipe-dir pantry --overlay "+ov) || !strings.HasSuffix(got, "curl.se") {
		t.Fatalf("closure call: %s", got)
	}
	if strings.Contains(strings.Join(f.calls[0], " "), "--build") {
		t.Fatal("the factory walks the runtime closure: no --build")
	}
	if got := strings.Join(f.calls[2], " "); got != "zpkb lint --dir "+work+" --check-newest-pinned --strict-resolve" {
		t.Fatalf("lint call: %s", got)
	}
	for _, p := range []string{"curl.se/ca-certs", "curl.se"} {
		if _, err := os.Stat(filepath.Join(work, "projects", p, "package.hcl")); err != nil {
			t.Fatalf("%s not staged: %v", p, err)
		}
	}
	if _, err := os.Stat(filepath.Join(work, "projects", "zlib.net")); err == nil {
		t.Fatal("zlib.net has no overlay recipe, nothing to stage")
	}
}

func TestPasses(t *testing.T) {
	f := &fake{closureOut: "zlib.net\ncurl.se\n", lintOut: "ok\n"}
	f.install(t)
	ov := overlayWith(t, "curl.se")
	code, so, se := do(t, args(ov, filepath.Join(t.TempDir(), "w")), map[string]string{"IN_RECIPES": "curl.se"})
	if code != 0 || !strings.Contains(so, "every newest version is pinned") {
		t.Fatalf("code %d\n%s\n%s", code, so, se)
	}
}

func TestNothingPinsNothingToJudge(t *testing.T) {
	f := &fake{closureOut: "zlib.net\n"}
	f.install(t)
	code, so, _ := do(t, args(overlayWith(t), filepath.Join(t.TempDir(), "w")), map[string]string{"IN_RECIPES": "zlib.net"})
	if code != 0 || !strings.Contains(so, "nothing to judge") || len(f.calls) != 2 {
		t.Fatalf("code %d, calls %v\n%s", code, f.calls, so)
	}
}

func TestLintThatDidNotJudgeRefuses(t *testing.T) {
	f := &fake{closureOut: "curl.se\n", lintCode: 2, lintErr: "boom"}
	f.install(t)
	code, _, se := do(t, args(overlayWith(t, "curl.se"), filepath.Join(t.TempDir(), "w")), map[string]string{"IN_RECIPES": "curl.se"})
	if code != 2 || !strings.Contains(se, "did not judge") || !strings.Contains(se, "boom") {
		t.Fatalf("code %d: %s", code, se)
	}
}

func TestClosureThatFailedRefuses(t *testing.T) {
	f := &fake{closureCode: 1, closureErr: "no recipe"}
	f.install(t)
	code, _, se := do(t, args(overlayWith(t), filepath.Join(t.TempDir(), "w")), map[string]string{"IN_RECIPES": "x.org"})
	if code != 2 || !strings.Contains(se, "no pin was judged") {
		t.Fatalf("code %d: %s", code, se)
	}
}

func TestClosureOutputIsNotTrusted(t *testing.T) {
	for _, bad := range []string{"../etc", "a/../b", "a..b", "/abs", "has\x00bad"} {
		f := &fake{closureOut: bad + "\n"}
		f.install(t)
		code, _, se := do(t, args(overlayWith(t), filepath.Join(t.TempDir(), "w")), map[string]string{"IN_RECIPES": "x.org"})
		if code != 2 || !strings.Contains(se, "not a project name") {
			t.Fatalf("%q: code %d: %s", bad, code, se)
		}
	}
}

func TestStandsDownWhenNewestIsNotWhatIsBuilt(t *testing.T) {
	for k, why := range map[string]string{
		"IN_LOCK":        "lock",
		"IN_VERSIONS":    "versions",
		"IN_MIRROR_FROM": "mirror_from",
		"IN_TEST_ONLY":   "test_only",
	} {
		f := &fake{}
		f.install(t)
		code, so, _ := do(t, args("o", "w"), map[string]string{k: "x", "IN_RECIPES": "curl.se"})
		if code != 0 || !strings.Contains(so, "not judged") || !strings.Contains(so, why) || len(f.calls) != 0 {
			t.Fatalf("%s: code %d calls %v\n%s", k, code, f.calls, so)
		}
	}
}

func TestNoClosureJudgesOnlyWhatWasNamed(t *testing.T) {
	f := &fake{lintOut: "ok\n"}
	f.install(t)
	ov := overlayWith(t, "curl.se", "zlib.net")
	work := filepath.Join(t.TempDir(), "w")
	code, _, se := do(t, args(ov, work), map[string]string{"IN_RECIPES": "curl.se", "IN_NO_CLOSURE": "1"})
	if code != 0 || len(f.calls) != 1 || f.calls[0][1] != "lint" {
		t.Fatalf("code %d calls %v: %s", code, f.calls, se)
	}
	if _, err := os.Stat(filepath.Join(work, "projects", "zlib.net")); err == nil {
		t.Fatal("zlib.net was not requested")
	}
}

func TestAnExplicitConstraintIsNotJudged(t *testing.T) {
	// curl.se@=8.0.0 builds 8.0.0, not the newest; its closure still counts.
	f := &fake{closureOut: "zlib.net\ncurl.se\n", lintOut: "ok\n"}
	f.install(t)
	ov := overlayWith(t, "curl.se", "zlib.net")
	work := filepath.Join(t.TempDir(), "w")
	code, _, se := do(t, args(ov, work), map[string]string{"IN_RECIPES": "curl.se@=8.0.0"})
	if code != 0 {
		t.Fatalf("code %d: %s", code, se)
	}
	if got := f.calls[0][len(f.calls[0])-1]; got != "curl.se" {
		t.Fatalf("closure must be asked for the bare project, got %q", got)
	}
	if _, err := os.Stat(filepath.Join(work, "projects", "curl.se")); err == nil {
		t.Fatal("curl.se@=8.0.0 must not be judged against the newest")
	}
	if _, err := os.Stat(filepath.Join(work, "projects", "zlib.net", "package.hcl")); err != nil {
		t.Fatal("zlib.net is a dependency and must be judged")
	}
}

func TestAProjectHeldByItsDependentsIsNotJudged(t *testing.T) {
	// openssl.org ^3 is built at the newest 3.x, and the dependent-held root
	// curl.se is judged unless pin_to_dependents holds it too.
	cons := "openssl.org\n    ^3             asked by curl.se\ncurl.se\n    ^8  asked by x.org\n\t\n"
	for _, pin := range []string{"", "1"} {
		f := &fake{closureOut: "openssl.org\ncurl.se\nzlib.net\n", constraintsOut: cons, lintOut: "ok\n"}
		f.install(t)
		ov := overlayWith(t, "openssl.org", "curl.se", "zlib.net")
		work := filepath.Join(t.TempDir(), "w")
		code, so, se := do(t, args(ov, work), map[string]string{"IN_RECIPES": "curl.se", "IN_PIN_TO_DEPENDENTS": pin})
		if code != 0 || !strings.Contains(so, "not judged, built at the version their dependents require") {
			t.Fatalf("pin %q: code %d\n%s\n%s", pin, code, so, se)
		}
		_, errO := os.Stat(filepath.Join(work, "projects", "openssl.org"))
		_, errC := os.Stat(filepath.Join(work, "projects", "curl.se"))
		_, errZ := os.Stat(filepath.Join(work, "projects", "zlib.net"))
		if errO == nil || errZ != nil || (errC == nil) != (pin == "") {
			t.Fatalf("pin %q: staged openssl=%v curl=%v zlib=%v", pin, errO == nil, errC == nil, errZ == nil)
		}
		if got := strings.Join(f.calls[1], " "); !strings.HasPrefix(got, "zpkb closure --constraints=true --recipe-dir pantry") {
			t.Fatalf("constraints call: %s", got)
		}
	}
}

func TestConstraintsThatFailedRefuse(t *testing.T) {
	f := &fake{closureOut: "curl.se\n", constraintsCode: 1, constraintsErr: "boom"}
	f.install(t)
	code, _, se := do(t, args(overlayWith(t, "curl.se"), filepath.Join(t.TempDir(), "w")), map[string]string{"IN_RECIPES": "curl.se"})
	if code != 2 || !strings.Contains(se, "constraints were not read") || !strings.Contains(se, "boom") {
		t.Fatalf("code %d: %s", code, se)
	}
}

func TestConstraintsOutputIsNotTrusted(t *testing.T) {
	f := &fake{closureOut: "curl.se\n", constraintsOut: "../etc\n"}
	f.install(t)
	code, _, se := do(t, args(overlayWith(t), filepath.Join(t.TempDir(), "w")), map[string]string{"IN_RECIPES": "curl.se"})
	if code != 2 || !strings.Contains(se, "--constraints printed") {
		t.Fatalf("code %d: %s", code, se)
	}
}

func TestBlankRecipesReadsTheFile(t *testing.T) {
	f := &fake{closureOut: "curl.se\n", lintOut: "ok\n"}
	f.install(t)
	list := filepath.Join(t.TempDir(), "recipes.txt")
	if err := os.WriteFile(list, []byte("# a comment\ncurl.se # trailing\n\nzlib.net\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, _, se := do(t, args(overlayWith(t, "curl.se"), filepath.Join(t.TempDir(), "w"), "--recipes-file", list), nil)
	if code != 0 {
		t.Fatalf("code %d: %s", code, se)
	}
	if got := strings.Join(f.calls[0][len(f.calls[0])-2:], " "); got != "curl.se zlib.net" {
		t.Fatalf("closure asked for %q", got)
	}
}

func TestRequestedErrors(t *testing.T) {
	dir := t.TempDir()
	if _, _, err := requested("", filepath.Join(dir, "missing.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a missing list must be reported as missing: %v", err)
	}
	empty := filepath.Join(dir, "empty.txt")
	if err := os.WriteFile(empty, []byte("# nothing\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := requested("", empty); err == nil || !strings.Contains(err.Error(), "not a pass") {
		t.Fatalf("an empty list is not a pass: %v", err)
	}
	long := filepath.Join(dir, "long.txt")
	if err := os.WriteFile(long, []byte(strings.Repeat("x", 1<<20)), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := requested("", long); !errors.Is(err, bufio.ErrTooLong) {
		t.Fatalf("a line over the scanner's limit must say so: %v", err)
	}
	f := &fake{}
	f.install(t)
	code, _, se := do(t, args("o", filepath.Join(t.TempDir(), "w"), "--recipes-file", filepath.Join(dir, "missing.txt")), nil)
	if code != 2 || !strings.Contains(se, "no such file") || len(f.calls) != 0 {
		t.Fatalf("code %d calls %v: %s", code, f.calls, se)
	}
}

func TestStageErrors(t *testing.T) {
	// work's parent is missing
	if _, err := stage(t.TempDir(), filepath.Join(t.TempDir(), "no", "such", "w"), nil); err == nil {
		t.Fatal("Mkdir of a work dir without a parent must fail")
	}
	// work exists: refused, never emptied
	if _, err := stage(t.TempDir(), t.TempDir(), nil); err == nil {
		t.Fatal("an existing work dir must be refused")
	}
	// package.hcl is a directory: ReadFile fails with something other than not-exist
	ov := overlayWith(t, "a/package.hcl")
	if _, err := stage(ov, filepath.Join(t.TempDir(), "w"), []string{"a"}); err == nil {
		t.Fatal("an unreadable recipe must be an error, not a skipped project")
	}
	// the two writes fail
	oldMk, oldWr := mkdirAll, writeFile
	t.Cleanup(func() { mkdirAll, writeFile = oldMk, oldWr })
	ov = overlayWith(t, "x")
	mkdirAll = func(string, os.FileMode) error { return os.ErrPermission }
	if _, err := stage(ov, filepath.Join(t.TempDir(), "w"), []string{"x"}); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("a failing MkdirAll must be the error returned: %v", err)
	}
	mkdirAll = oldMk
	writeFile = func(string, []byte, os.FileMode) error { return os.ErrPermission }
	if _, err := stage(ov, filepath.Join(t.TempDir(), "w"), []string{"x"}); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("a failing WriteFile must be the error returned: %v", err)
	}
}

func TestStageErrorIsReported(t *testing.T) {
	f := &fake{closureOut: "curl.se\n"}
	f.install(t)
	code, _, se := do(t, args(overlayWith(t, "curl.se"), t.TempDir()), map[string]string{"IN_RECIPES": "curl.se"})
	if code != 2 || !strings.Contains(se, "pinpreflight:") {
		t.Fatalf("code %d: %s", code, se)
	}
}

func TestUsage(t *testing.T) {
	if code, _, se := do(t, []string{"--nope"}, nil); code != 2 || strings.Contains(se, "are all required") {
		t.Fatalf("a bad flag is a usage error of its own, got %d %q", code, se)
	}
	if code, _, se := do(t, []string{"--zpkb", "z"}, nil); code != 2 || !strings.Contains(se, "are all required") {
		t.Fatalf("missing flags: %d %s", code, se)
	}
}

func TestRunCmd(t *testing.T) {
	// the real seam, against the toolchain this test already needs
	if out, _, code := runCmd("go", "version"); code != 0 || !strings.Contains(out, "go version") {
		t.Fatalf("go version: %d %q", code, out)
	}
	if _, se, code := runCmd("go", "definitely-not-a-subcommand"); code != 2 || !strings.Contains(se, "unknown command") {
		t.Fatalf("a failing command must report its exit code and stderr, got %d %q", code, se)
	}
	if _, msg, code := runCmd("/nonexistent/binary"); code != -1 || !strings.Contains(msg, "nonexistent") {
		t.Fatalf("a command that never started is -1 with a reason, got %d %q", code, msg)
	}
}

func TestMain_(t *testing.T) {
	oldExit, oldArgs := osExit, os.Args
	t.Cleanup(func() { osExit, os.Args = oldExit, oldArgs })
	got := -1
	osExit = func(c int) { got = c }
	os.Args = []string{"pinpreflight", "--nope"}
	main()
	if got != 2 {
		t.Fatalf("main exited %d, want 2", got)
	}
}
