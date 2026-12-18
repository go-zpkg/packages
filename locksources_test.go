package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/go-zpkg/zpkb/sourcelock"
)

// Pass 2 of the seed reads its sources offline, from the store, by the digests
// of `<lock>.sources` (builder/sovereign-build.sh refuses with
// PASS2-SOURCES-MISSING when the file is not beside the lock). The sidecar was
// never committed (go-zpkg/packages#580 added the offline path and the
// README text; #585, #596, #600 and #601 regenerated the lock and committed
// only the .hcl), so seed pass 2e failed on every build shard after the lock
// had been pinned. This gate is the PR-time half: every lock a seed pass can
// be dispatched with carries its sidecar, bound to it and covering it.

// lockPinRE matches a pin line of a lock: `  "<project>" = { version = ...`.
var lockPinRE = regexp.MustCompile(`(?m)^  "([^"]+)" = \{ *version`)

// checkLockSources is the verdict for one lock: its sidecar exists, was
// computed for exactly these bytes (sourcelock's `lock <sha256>` binding), and
// says something about every pinned project.
func checkLockSources(lockPath string) error {
	data, err := os.ReadFile(lockPath)
	if err != nil {
		return err
	}
	if _, err := os.Stat(sourcelock.Path(lockPath)); err != nil {
		return fmt.Errorf("%s has no sidecar %s (%v): regenerate it with `zpkb lock -sources -o %s` (zpkb >= v0.142.6) and commit both", lockPath, sourcelock.Path(lockPath), err, lockPath)
	}
	lk, err := sourcelock.ReadFor(lockPath)
	if err != nil {
		return err
	}
	pins := lockPinRE.FindAllStringSubmatch(string(data), -1)
	if len(pins) == 0 {
		return fmt.Errorf("%s: no pin found, the gate would check nothing", lockPath)
	}
	var missing []string
	for _, p := range pins {
		if !lk.Knows(p[1]) {
			missing = append(missing, p[1])
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("%s does not cover %d pinned project(s): %s", sourcelock.Path(lockPath), len(missing), strings.Join(missing, ", "))
	}
	return nil
}

// Every committed lock has a sidecar that belongs to it.
func TestEveryLockHasItsSources(t *testing.T) {
	locks, err := filepath.Glob("locks/*.lock.hcl")
	if err != nil {
		t.Fatal(err)
	}
	if len(locks) == 0 {
		t.Fatal("no lock under locks/: the gate would check nothing")
	}
	for _, l := range locks {
		if err := checkLockSources(l); err != nil {
			t.Errorf("%v", err)
		}
	}
}

// The gate itself, on a scratch lock: it fails without the sidecar, with a
// sidecar of another lock, and with one that skips a pin; it passes only for a
// bound and complete one.
func TestLockSourcesGateFailsWithoutTheFile(t *testing.T) {
	lock := []byte("locked = {\n" +
		"  \"gnu.org/m4\" = { version = \"1.4.21\", spec = \"sha256:aa\", tag = \"m4-1.4.21.tar.xz\" }\n" +
		"  \"gnu.org/sed\" = { version = \"4.10\", spec = \"sha256:bb\", tag = \"sed-4.10.tar.xz\" }\n" +
		"}\n")
	hex64 := strings.Repeat("ab", 32)
	sidecar := func(bound []byte, projects ...string) []byte {
		lk := sourcelock.Lock{LockSHA256: sourcelock.DigestOf(bound)}
		for _, p := range projects {
			lk.Sources = append(lk.Sources, sourcelock.Source{Project: p, SHA256: hex64, URL: "https://x/" + p + ".tar.xz"})
		}
		return lk.Render()
	}
	for _, c := range []struct {
		name    string
		sidecar []byte // nil: no file
		want    string // "" = pass
	}{
		{"missing", nil, "has no sidecar"},
		{"complete", sidecar(lock, "gnu.org/m4", "gnu.org/sed"), ""},
		{"another lock", sidecar([]byte("other"), "gnu.org/m4", "gnu.org/sed"), sourcelock.RefusalStale},
		{"skips a pin", sidecar(lock, "gnu.org/m4"), "gnu.org/sed"},
	} {
		dir := t.TempDir()
		path := filepath.Join(dir, "x.lock.hcl")
		if err := os.WriteFile(path, lock, 0o600); err != nil {
			t.Fatal(err)
		}
		if c.sidecar != nil {
			if err := os.WriteFile(sourcelock.Path(path), c.sidecar, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		err := checkLockSources(path)
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: %v", c.name, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: err %v, want it to say %q", c.name, err, c.want)
		}
	}
}
