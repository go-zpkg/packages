package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestValidLockPath(t *testing.T) {
	for p, want := range map[string]string{
		"locks/seed-pass2.lock.hcl": "",
		"seed-pass2.lock.hcl":       "not under locks/",
		"locks/x.hcl":               "does not end in .lock.hcl",
		"locks/../x.lock.hcl":       "contains ..",
		"locks/a\\b.lock.hcl":       "forbidden character",
		"locks/a\nb.lock.hcl":       "forbidden character",
		"locks/sub/x.lock.hcl":      "not directly under locks/",
		"locks/.lock.hcl":           "has no name",
	} {
		err := validLockPath(p)
		switch {
		case want == "" && err != nil:
			t.Errorf("%q refused: %v", p, err)
		case want != "" && (err == nil || !strings.Contains(err.Error(), want)):
			t.Errorf("%q: err = %v, want %q", p, err, want)
		}
	}
}

// inRepo runs the test from the repository root, where locks/ is.
func inRepo(t *testing.T) { t.Helper(); t.Chdir("..") }

func args(t *testing.T, extra ...string) []string {
	t.Helper()
	a := []string{"--zpkb", "zpkb", "--pantry-dir", "P", "--overlay-dir", "O", "--out-dir", filepath.Join(t.TempDir(), "out")}
	return append(a, extra...)
}

func TestRunRefusals(t *testing.T) {
	inRepo(t)
	for name, tc := range map[string]struct {
		args []string
		want string
		code int
	}{
		"bad flag":     {[]string{"--nope"}, "flag provided but not defined", 2},
		"missing flag": {[]string{"--lock", "locks/seed-pass2.lock.hcl"}, "are required", 2},
		"bad path":     {append(args(t), "--lock", "../etc/passwd"), "not under locks/", 2},
		"unreadable":   {append(args(t), "--lock", "locks/none.lock.hcl"), "none.lock.hcl", 2},
	} {
		t.Run(name, func(t *testing.T) {
			var out, errb bytes.Buffer
			if got := run(tc.args, &out, &errb); got != tc.code || !strings.Contains(errb.String(), tc.want) {
				t.Fatalf("code %d, stderr %q; want %d and %q", got, errb.String(), tc.code, tc.want)
			}
			// A flag error stops there: it is not followed by the
			// "required" refusal of a run that went on.
			if name == "bad flag" && strings.Contains(errb.String(), "are required") {
				t.Fatalf("a bad flag went on to the required-flags check: %q", errb.String())
			}
		})
	}
}

func TestValidateOnlyChecksThePathAndNothingElse(t *testing.T) {
	for p, want := range map[string]int{
		"locks/seed-pass2.lock.hcl": 0,
		"../etc/passwd":             2,
		"":                          2,
	} {
		var errb bytes.Buffer
		// No other flag is given: validation must not demand them.
		if got := run([]string{"--validate-only", "--lock", p}, io.Discard, &errb); got != want {
			t.Errorf("%q: exit %d (%q), want %d", p, got, errb.String(), want)
		}
		if want == 2 && !strings.Contains(errb.String(), "lockregen:") {
			t.Errorf("%q: refusal not explained: %q", p, errb.String())
		}
	}
}

func writeLock(t *testing.T, roots string) string {
	t.Helper()
	d := filepath.Join(t.TempDir(), "locks")
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "lockfile_version = 1\nzpkb = \"v0.1.0\"\nplatform = \"linux/x86-64\"\ngenerated = \"2026-01-01T00:00:00Z\"\n" +
		"pantry = \"" + strings.Repeat("a", 40) + "\"\noverlay = \"" + strings.Repeat("b", 40) + "\"\npinned = \"recipes\"\n" + roots +
		"\n\nlocked = {\n  \"x.org/y\" = { version = \"1.0\", spec = \"sha256:" + strings.Repeat("c", 64) + "\", tag = \"v1.0\" }\n}\n"
	p := filepath.Join(d, "t.lock.hcl")
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRunRootsRefusals(t *testing.T) {
	for name, tc := range map[string]struct{ roots, want string }{
		"no roots":     {"roots = []", "names no roots"},
		"flag as root": {`roots = ["-o"]`, "would be read as a flag"},
	} {
		t.Run(name, func(t *testing.T) {
			p := writeLock(t, tc.roots)
			t.Chdir(filepath.Dir(filepath.Dir(p)))
			var errb bytes.Buffer
			a := append(args(t), "--lock", "locks/t.lock.hcl")
			if got := run(a, io.Discard, &errb); got != 2 || !strings.Contains(errb.String(), tc.want) {
				t.Fatalf("code %d, stderr %q; want 2 and %q", got, errb.String(), tc.want)
			}
		})
	}
}

func TestRunPassesTheRootsOfTheLockToZpkb(t *testing.T) {
	p := writeLock(t, `roots = ["a.org/one@=1.0", "b.org/two"]`)
	t.Chdir(filepath.Dir(filepath.Dir(p)))
	var got []string
	old := runZpkb
	t.Cleanup(func() { runZpkb = old })
	runZpkb = func(bin string, a []string, _, _ io.Writer) error {
		got = append([]string{bin}, a...)
		out := a[slices.Index(a, "-o")+1]
		for _, f := range []string{out, out + ".sources"} {
			if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
				return err
			}
		}
		return nil
	}
	out := filepath.Join(t.TempDir(), "out")
	var stdout bytes.Buffer
	code := run([]string{"--lock", "locks/t.lock.hcl", "--zpkb", "ZP", "--pantry-dir", "P", "--overlay-dir", "O",
		"--overrides", "OV", "--out-dir", out}, &stdout, io.Discard)
	want := []string{"ZP", "lock", "-sources", "-o", filepath.Join(out, "t.lock.hcl"),
		"-recipe-dir", "P", "-overlay", "O", "-overrides", "OV", "a.org/one@=1.0", "b.org/two"}
	if code != 0 || !slices.Equal(got, want) {
		t.Fatalf("code %d, zpkb argv %q, want %q", code, got, want)
	}
	if !strings.Contains(stdout.String(), "from 2 roots") {
		t.Errorf("stdout %q", stdout.String())
	}
}

func TestRunReportsAZpkbFailureAndAnEmptyResult(t *testing.T) {
	p := writeLock(t, `roots = ["a.org/one"]`)
	t.Chdir(filepath.Dir(filepath.Dir(p)))
	old := runZpkb
	t.Cleanup(func() { runZpkb = old })
	base := []string{"--lock", "locks/t.lock.hcl", "--zpkb", "ZP", "--pantry-dir", "P", "--overlay-dir", "O"}
	run1 := func(t *testing.T) (int, string) {
		var errb bytes.Buffer
		return run(append(base, "--out-dir", filepath.Join(t.TempDir(), "o")), io.Discard, &errb), errb.String()
	}

	runZpkb = func(string, []string, io.Writer, io.Writer) error { return exec.Command("false").Run() }
	if code, msg := run1(t); code != 1 || !strings.Contains(msg, "zpkb lock exited 1") {
		t.Errorf("exit failure: %d %q", code, msg)
	}
	runZpkb = func(string, []string, io.Writer, io.Writer) error { return errors.New("no such binary") }
	if code, msg := run1(t); code != 1 || !strings.Contains(msg, "no such binary") {
		t.Errorf("start failure: %d %q", code, msg)
	}
	runZpkb = func(string, []string, io.Writer, io.Writer) error { return nil }
	if code, msg := run1(t); code != 1 || !strings.Contains(msg, "missing or empty") {
		t.Errorf("empty result: %d %q", code, msg)
	}
	if code := run(append(base, "--out-dir", "/dev/null/x"), io.Discard, io.Discard); code != 2 {
		t.Errorf("unwritable out-dir: %d", code)
	}
}

func TestMainExitsWithRunsCode(t *testing.T) {
	var code int
	old := osExit
	t.Cleanup(func() { osExit = old })
	osExit = func(c int) { code = c }
	oldArgs := os.Args
	t.Cleanup(func() { os.Args = oldArgs })
	os.Args = []string{"lockregen"}
	main()
	if code != 2 {
		t.Fatalf("exit %d, want 2", code)
	}
}

func TestRealRunZpkbRunsAProgram(t *testing.T) {
	if err := runZpkb("true", nil, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := runZpkb("false", nil, io.Discard, io.Discard); err == nil {
		t.Fatal("a failing program reported success")
	}
}
