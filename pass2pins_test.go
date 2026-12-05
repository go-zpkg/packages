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
