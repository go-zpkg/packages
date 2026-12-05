package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// ⛔ THE ROOTFS NEVER GETS THE HOST'S STUB, AND A NAME IT CANNOT RESOLVE STOPS
// THE BUILD BEFORE THE FIRST PROJECT (pass-1 hardening; seed pass 2z7 was a
// pass 2 whose network namespace has no resolver, a different cause).
func TestTheRootfsResolverIsNeverACopyOfTheHostFile(t *testing.T) {
	for _, f := range []string{"builder/sovereign-build.sh", "builder/sovereign-zpkb.sh"} {
		sh := readText(t, f)
		if strings.Contains(sh, `cp /etc/resolv.conf`) {
			t.Errorf("%s copies the host's resolv.conf (a systemd-resolved stub)", f)
		}
		if !strings.Contains(sh, "rootfs-resolv.sh") {
			t.Errorf("%s does not install the rootfs resolver through rootfs-resolv.sh", f)
		}
	}
	src := readText(t, "builder/rootfs-resolv.sh")
	if !strings.Contains(src, "/run/systemd/resolve/resolv.conf") {
		t.Error("rootfs-resolv.sh does not read systemd-resolved's upstream list")
	}
}

func TestTheDNSGateRunsInTheChrootBeforeTheFactoryAndIsDocumented(t *testing.T) {
	sh := readText(t, "builder/sovereign-build.sh")
	gate := strings.Index(sh, "/usr/local/bin/dns-gate")
	exec := strings.Index(sh, `exec chroot "$r" /usr/local/bin/zpkx`)
	if gate < 0 || exec < 0 || gate > exec {
		t.Fatalf("the DNS gate is not run before the factory (gate %d, exec %d)", gate, exec)
	}
	if !strings.Contains(sh, `[ -z "$netallow" ]`) {
		t.Error("the DNS gate is not skipped for a second pass, which has no DNS by design")
	}
	g := readText(t, "builder/dns-gate.sh")
	for _, want := range []string{"ROOTFS-DNS-UNREACHABLE", "ftp.gnu.org", "github.com"} {
		if !strings.Contains(g, want) {
			t.Errorf("dns-gate.sh lacks %q", want)
		}
	}
	if !strings.Contains(readText(t, "builder/README.md"), "`ROOTFS-DNS-UNREACHABLE`") {
		t.Error("builder/README.md does not document ROOTFS-DNS-UNREACHABLE")
	}
}

// The gate refuses an unresolvable name and says its code; a name that resolves
// passes. `.invalid` never resolves (RFC 2606).
func TestTheDNSGateRefusesAnUnresolvableName(t *testing.T) {
	if _, err := exec.LookPath("getent"); err != nil {
		t.Skip("no getent on this machine")
	}
	out, err := exec.Command("sh", "builder/dns-gate.sh", "no-such-host.invalid").CombinedOutput()
	if err == nil || !strings.Contains(string(out), "ROOTFS-DNS-UNREACHABLE") {
		t.Fatalf("want a ROOTFS-DNS-UNREACHABLE refusal, got err=%v out=%s", err, out)
	}
	out, err = exec.Command("sh", "builder/dns-gate.sh", "localhost").CombinedOutput()
	if err != nil {
		t.Fatalf("localhost must pass: %v\n%s", err, out)
	}
}

// rootfs-resolv.sh writes a file with no loopback nameserver, whatever the host
// has: run against a rootfs dir, whichever source it picks is checked.
func TestTheRootfsResolverHasNoLoopbackNameserver(t *testing.T) {
	root := t.TempDir()
	if out, err := exec.Command("sh", "builder/rootfs-resolv.sh", root).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	b, err := os.ReadFile(filepath.Join(root, "etc", "resolv.conf"))
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, "nameserver 127.") || strings.TrimSpace(l) == "nameserver ::1" {
			t.Errorf("loopback nameserver installed: %q", l)
		}
	}
}

// A host with only a loopback stub, or no readable resolver file, must make
// rootfs-resolv.sh refuse (ROOTFS-RESOLV-EMPTY, naming the files it read), never
// write an empty resolv.conf.
func TestTheRootfsResolverRefusesWhenNoUpstreamNameserver(t *testing.T) {
	stub := filepath.Join(t.TempDir(), "stub.conf")
	if err := os.WriteFile(stub, []byte("nameserver 127.0.0.53\nnameserver ::1\noptions edns0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, sources := range map[string]string{
		"loopback stub only": stub,
		"nothing readable":   filepath.Join(t.TempDir(), "absent.conf"),
	} {
		root := t.TempDir()
		cmd := exec.Command("sh", "builder/rootfs-resolv.sh", root)
		cmd.Env = append(os.Environ(), "ROOTFS_RESOLV_SOURCES="+sources)
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "ROOTFS-RESOLV-EMPTY") {
			t.Fatalf("%s: want a ROOTFS-RESOLV-EMPTY refusal, got err=%v out=%s", name, err, out)
		}
		var ee *exec.ExitError
		if !errors.As(err, &ee) || ee.ExitCode() != 3 {
			t.Fatalf("%s: want exit code 3, got %v", name, err)
		}
		if name == "loopback stub only" && !strings.Contains(string(out), stub) {
			t.Errorf("%s: the refusal does not name %s: %s", name, stub, out)
		}
		if _, err := os.Stat(filepath.Join(root, "etc", "resolv.conf")); err == nil {
			t.Errorf("%s: an empty resolv.conf was written", name)
		}
	}
	if !strings.Contains(readText(t, "builder/README.md"), "`ROOTFS-RESOLV-EMPTY`") {
		t.Error("builder/README.md does not document ROOTFS-RESOLV-EMPTY")
	}
}

// The failure lists must reach the upload steps when the build fails: the copy
// out must not sit after a command `-e` can end the step on.
func TestTheFailureListsAreCopiedOutEvenWhenTheBuildFails(t *testing.T) {
	build := stepOf(t, readText(t, ".github/workflows/build.yml"), "build + publish this chunk")
	run := strings.Index(build, "builder/sovereign-build.sh")
	rc := strings.Index(build, "|| rc=$?")
	cp := strings.Index(build, "for f in failures.txt failures-detail.txt tests.txt")
	exit := strings.Index(build, `exit "$rc"`)
	if run < 0 || rc < run || cp < rc || exit < cp {
		t.Fatalf("order wrong: run %d, || rc %d, copy %d, exit %d", run, rc, cp, exit)
	}
}
