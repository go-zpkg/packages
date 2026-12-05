package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// ⛔ THE ROOTFS NEVER GETS THE HOST'S STUB, AND A NAME IT CANNOT RESOLVE STOPS
// THE BUILD BEFORE THE FIRST PROJECT (seed pass 2z7, run 47557225664: 44 projects
// each died on `lookup ftp.gnu.org on 127.0.0.53:53: connection refused`).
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
