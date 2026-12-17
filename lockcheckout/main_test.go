package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-zpkg/artifact"
)

// repoAt makes a one-commit repository holding marker and returns its path and
// the commit.
func repoAt(t *testing.T, marker string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) string {
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "-q")
	if err := os.WriteFile(filepath.Join(dir, "marker"), []byte(marker), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "marker")
	run("commit", "-q", "-m", "first")
	first := run("rev-parse", "HEAD")
	// A second commit, so the lock's commit is not the head.
	if err := os.WriteFile(filepath.Join(dir, "marker"), []byte("moved"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("commit", "-q", "-am", "second")
	return dir, first
}

func lockWith(t *testing.T, pantry, overlay string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "x.lock.hcl")
	src := artifact.RenderLock(artifact.Lock{Platform: "linux/x86-64", Pantry: pantry, Overlay: overlay,
		Pins: []artifact.LockPin{{Project: "zlib.net", Version: "1.3.1"}}})
	if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func call(args ...string) (int, string, string) {
	var o, e bytes.Buffer
	c := run(args, &o, &e)
	return c, o.String(), e.String()
}

// The commit the lock names is what is checked out, not the head.
func TestCheckoutPutsBothAtTheLocksCommits(t *testing.T) {
	pantryRepo, pantrySHA := repoAt(t, "pantry-at-lock")
	overlayRepo, overlaySHA := repoAt(t, "overlay-at-lock")
	lock := lockWith(t, pantrySHA, overlaySHA)
	root := t.TempDir()
	pd, od := filepath.Join(root, "p"), filepath.Join(root, "o")
	code, out, errs := call("--lock", lock, "--pantry-dir", pd, "--overlay-dir", od, "--pantry-url", pantryRepo, "--overlay-url", overlayRepo)
	if code != 0 {
		t.Fatalf("code %d: %s", code, errs)
	}
	for _, c := range []struct{ dir, want string }{{pd, "pantry-at-lock"}, {od, "overlay-at-lock"}} {
		got, err := os.ReadFile(filepath.Join(c.dir, "marker"))
		if err != nil || string(got) != c.want {
			t.Errorf("%s: %q, %v (head would be \"moved\")", c.dir, got, err)
		}
	}
	if !strings.Contains(out, "pantry at "+pantrySHA) || !strings.Contains(out, "overlay at "+overlaySHA) {
		t.Errorf("stdout: %q", out)
	}
}

func TestUsageAndHeaderRefusals(t *testing.T) {
	good := strings.Repeat("a", 40)
	// Every required flag precedes the bad one: a parse error that was ignored
	// would carry on and succeed (exit 0), not stop (exit 2).
	oldGit := git
	git = func(...string) error { return nil }
	code, _, errs := call("--lock", lockWith(t, good, good), "--pantry-dir", "p", "--overlay-dir", "o", "--nope")
	git = oldGit
	if code != 2 || !strings.Contains(errs, "flag provided but not defined: -nope") {
		t.Errorf("a bad flag: %d %q", code, errs)
	}
	if code, _, errs := call(); code != 2 || !strings.Contains(errs, "are required") {
		t.Errorf("no flags: %d %q", code, errs)
	}
	absent := filepath.Join(t.TempDir(), "absent")
	if code, _, errs := call("--lock", absent, "--pantry-dir", "p", "--overlay-dir", "o"); code != 2 || !strings.Contains(errs, absent) {
		t.Errorf("an unreadable lock: %d %q", code, errs)
	}
	// The header is data and ends up on a command line: anything but a full
	// lowercase SHA is refused before git is asked.
	for _, bad := range []string{"", "main", "--upload-pack=x", strings.ToUpper(good), good[:39]} {
		var asked bool
		old := git
		git = func(...string) error { asked = true; return nil }
		code, _, errs := call("--lock", lockWith(t, bad, good), "--pantry-dir", "p", "--overlay-dir", "o")
		git = old
		if code != 2 || asked || !strings.Contains(errs, "pantry commit") {
			t.Errorf("pantry %q: code %d asked %v err %q", bad, code, asked, errs)
		}
	}
	old := git
	defer func() { git = old }()
	git = func(...string) error { return nil }
	if code, _, errs := call("--lock", lockWith(t, good, "zzz"), "--pantry-dir", "p", "--overlay-dir", "o"); code != 2 || !strings.Contains(errs, "overlay commit") {
		t.Errorf("a bad overlay commit: %d %q", code, errs)
	}
}

func TestAGitFailureIsReportedNotSwallowed(t *testing.T) {
	good := strings.Repeat("b", 40)
	old := git
	defer func() { git = old }()
	git = func(...string) error { return errors.New("boom") }
	if code, _, errs := call("--lock", lockWith(t, good, good), "--pantry-dir", "p", "--overlay-dir", "o"); code != 1 || !strings.Contains(errs, "pantry: boom") {
		t.Errorf("%d %q", code, errs)
	}
	// The real git, a commit its remote does not have.
	git = old
	repo, _ := repoAt(t, "x")
	code, _, errs := call("--lock", lockWith(t, good, good), "--pantry-dir", filepath.Join(t.TempDir(), "p"), "--overlay-dir", filepath.Join(t.TempDir(), "o"), "--pantry-url", repo, "--overlay-url", repo)
	if code != 1 || !strings.Contains(errs, "git ") {
		t.Errorf("a commit the remote lacks: %d %q", code, errs)
	}
}

func TestMainExitsWithRunsCode(t *testing.T) {
	oldExit, oldArgs := osExit, os.Args
	defer func() { osExit, os.Args = oldExit, oldArgs }()
	var got int
	osExit = func(c int) { got = c }
	os.Args = []string{"lockcheckout"}
	main()
	if got != 2 {
		t.Errorf("main exited %d, want 2", got)
	}
}
