package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// ⛔ PASS2-UNPINNED, runner side: a second pass refuses to start (exit 3, the
// code and every unpinned project in the text) unless each project it builds has
// an exact pin in the lock.
func TestPass2PinsRefusesAnUnpinnedProject(t *testing.T) {
	lock := filepath.Join(t.TempDir(), "pass2.lock.hcl")
	body := "\"lz4.org\" = { version = \"1.10.0\" }\n" +
		"\"gnu.org/make\" = { version = \"^4.4\" }\n" +
		"\"zlib.net\" = { version = \"1.3.2\" }\n"
	if err := os.WriteFile(lock, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) (string, error) {
		out, err := exec.Command("sh", append([]string{"builder/pass2-pins.sh"}, args...)...).CombinedOutput()
		return string(out), err
	}
	refused := func(name, out string, err error, want ...string) {
		t.Helper()
		var ee *exec.ExitError
		if !errors.As(err, &ee) || ee.ExitCode() != 3 {
			t.Fatalf("%s: want exit code 3, got %v\n%s", name, err, out)
		}
		for _, w := range append([]string{"PASS2-UNPINNED: "}, want...) {
			if !strings.Contains(out, w) {
				t.Errorf("%s: the refusal lacks %q: %s", name, w, out)
			}
		}
	}

	out, err := run(lock, "lz4.org", "zlib.net")
	if err != nil {
		t.Fatalf("every project pinned exactly must pass: %v\n%s", err, out)
	}
	out, err = run(lock, "lz4.org", "gnu.org/make", "tukaani.org/xz")
	refused("range and absent", out, err, "gnu.org/make", "tukaani.org/xz", lock)
	if strings.Contains(out, "lz4.org") {
		t.Errorf("a pinned project is named as unpinned: %s", out)
	}
	out, err = run(lock)
	refused("whole lock", out, err, "gnu.org/make")
	out, err = run("")
	refused("no lock named", out, err, "no lock")
	out, err = run(filepath.Join(t.TempDir(), "absent.hcl"), "lz4.org")
	refused("lock absent", out, err, "no lock at")

	empty := filepath.Join(t.TempDir(), "empty.hcl")
	if err := os.WriteFile(empty, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	out, err = run(empty)
	refused("empty lock", out, err, "no pin")
}

// A pin that is not a concrete version, a key that only ends like the project,
// and a ranged duplicate behind an exact pin all REFUSE (exit 3, the code and the
// project named); a full lock of exact pins, bare and quoted keys, passes.
func TestPass2PinsGrammarAndKeyMatching(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	run := func(args ...string) (string, error) {
		out, err := exec.Command("sh", append([]string{"builder/pass2-pins.sh"}, args...)...).CombinedOutput()
		return string(out), err
	}
	for _, v := range []string{`@~1.2`, `=`, ``, `1.x`, `1.X.3`, `latest`, `next`, `^4.4`, `~1.2`, `>=1`, `1.2, 1.3`, `*`} {
		lock := write("bad.hcl", "\"proj.org/a\" = { version = \""+v+"\" }\n")
		out, err := run(lock, "proj.org/a")
		var ee *exec.ExitError
		if !errors.As(err, &ee) || ee.ExitCode() != 3 {
			t.Fatalf("version %q: want exit code 3, got %v\n%s", v, err, out)
		}
		for _, w := range []string{"PASS2-UNPINNED: ", "no exact pin in ", "proj.org/a"} {
			if !strings.Contains(out, w) {
				t.Errorf("version %q: the refusal lacks %q: %s", v, w, out)
			}
		}
	}
	cases := map[string]string{
		"suffix collision": "\"other/lz4.org\" = { version = \"1.10.0\" }\n",
		"bare suffix":      "xlz4.org = { version = \"1.10.0\" }\n",
		"ranged duplicate": "lz4.org = { version = \"1.10.0\" }\n\"lz4.org\" = { version = \"^1\" }\n",
		"range first":      "\"lz4.org\" = { version = \"^1\" }\nlz4.org = { version = \"1.10.0\" }\n",
	}
	for name, body := range cases {
		out, err := run(write("c.hcl", body), "lz4.org")
		var ee *exec.ExitError
		if !errors.As(err, &ee) || ee.ExitCode() != 3 {
			t.Fatalf("%s: want exit code 3, got %v\n%s", name, err, out)
		}
		if !strings.Contains(out, "PASS2-UNPINNED: no exact pin in ") || !strings.Contains(out, "lz4.org") {
			t.Errorf("%s: wrong refusal text: %s", name, out)
		}
	}

	full := write("full.hcl", "\"lz4.org\" = { version = \"1.10.0\" }\n"+
		"zlib.net = { version = \"v1.3.2\" }\n"+
		"  \"gnu.org/make\" = { version = \"4.4.1-rc.2+b5\" }\n"+
		"\"tukaani.org/xz\" = { version \"5.6.3\" }\n")
	for _, args := range [][]string{
		{full},
		{full, "lz4.org zlib.net", "gnu.org/make", "tukaani.org/xz"},
		{full, "lz4.org  zlib.net\ngnu.org/make tukaani.org/xz"},
		{full, "*"}, // a glob is a name, never expanded: it is absent from the lock
	} {
		out, err := run(args...)
		if len(args) == 2 && args[1] == "*" {
			var ee *exec.ExitError
			if !errors.As(err, &ee) || ee.ExitCode() != 3 || !strings.Contains(out, "no exact pin in") {
				t.Fatalf("glob project: want a refusal with exit code 3, got %v\n%s", err, out)
			}
			continue
		}
		if err != nil || !strings.Contains(out, "every project is pinned exactly") {
			t.Fatalf("%q: a full lock of exact pins must pass: %v\n%s", args, err, out)
		}
	}
}

// The build script runs the gate on a second pass before the lock is copied in
// and before the namespace exists, and the code is documented.
func TestPass2PinsRunsBeforeTheChrootAndIsDocumented(t *testing.T) {
	sh := readText(t, "builder/sovereign-build.sh")
	gate := strings.Index(sh, `"$here/pass2-pins.sh"`)
	copyLock := strings.Index(sh, `cp "$LOCK" "$root/lock.hcl"`)
	unshare := strings.Index(sh, "unshare --mount --pid --fork")
	if gate < 0 || copyLock < 0 || unshare < 0 || gate > copyLock || gate > unshare {
		t.Fatalf("the pins gate does not run before the lock copy and the unshare (gate %d, copy %d, unshare %d)", gate, copyLock, unshare)
	}
	if !strings.Contains(readText(t, "builder/README.md"), "`PASS2-UNPINNED`") {
		t.Error("builder/README.md does not document PASS2-UNPINNED")
	}
}
