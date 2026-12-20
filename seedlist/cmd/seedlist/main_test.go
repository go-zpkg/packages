package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-zpkg/packages/builder"
)

func overlayWith(t *testing.T, hcl string) string {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "projects", "go-zpkg", "base-toolchain")
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p, "package.hcl"), []byte(hcl), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func orderFile(t *testing.T, text string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "order.txt")
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPrintsTheUnionInOrderTxtOrder(t *testing.T) {
	ov := overlayWith(t, "members = {\n \"b.org\" = \"*\"\n \"gnu.org/glibc\" = \"*\"\n}\n")
	order := orderFile(t, "gnu.org/glibc\nlibcxx.llvm.org\nb.org\n")
	var out, errb bytes.Buffer
	if code := run([]string{"--overlay", ov, "--order", order}, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	// The order file first; what it does not name follows, sorted.
	want := "gnu.org/glibc libcxx.llvm.org b.org gnu.org/binutils go.dev kernel.org/linux-headers@~7.2"
	if got := strings.TrimSpace(out.String()); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestRefusesWithoutAnOverlayOrWithAnEmptySet(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run(nil, &out, &errb); code != 1 || !strings.Contains(errb.String(), "--overlay") {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	errb.Reset()
	ov := overlayWith(t, "members = {}\n")
	if code := run([]string{"--overlay", ov, "--order", orderFile(t, "a\n")}, &out, &errb); code != 1 {
		t.Fatalf("empty set: exit %d", code)
	}
	if code := run([]string{"--overlay", t.TempDir()}, &out, &errb); code != 1 {
		t.Fatalf("no set file: exit %d", code)
	}
}

// Each failure is reported as its own cause, never as another one downstream.
func TestEachFailureNamesItsOwnCause(t *testing.T) {
	good := overlayWith(t, "members = {\n \"b.org\" = \"*\"\n}\n")
	dir := t.TempDir()
	for name, c := range map[string]struct {
		args []string
		say  string
	}{
		"no set file":          {[]string{"--overlay", t.TempDir()}, "package.hcl"},
		"no order file":        {[]string{"--overlay", good, "--order", filepath.Join(dir, "absent.txt")}, "absent.txt"},
		"order is a directory": {[]string{"--overlay", good, "--order", dir}, "is a directory"},
	} {
		var out, errb bytes.Buffer
		if code := run(c.args, &out, &errb); code != 1 || !strings.Contains(errb.String(), c.say) || out.Len() != 0 {
			t.Errorf("%s: exit %d, stdout %q, stderr %q, want it to say %q", name, code, out.String(), errb.String(), c.say)
		}
	}
}

// Printing the bare names when the constraints cannot be read would hand out the
// list inputcheck refuses.
func TestPrintsNothingWithoutReadableConstraints(t *testing.T) {
	old := builder.Toolchain
	t.Cleanup(func() { builder.Toolchain = old })
	builder.Toolchain = "# nothing\n"
	ov := overlayWith(t, "members = {\n \"b.org\" = \"*\"\n}\n")
	var out, errb bytes.Buffer
	code := run([]string{"--overlay", ov, "--order", orderFile(t, "b.org\n")}, &out, &errb)
	if code != 1 || !strings.Contains(errb.String(), "builder/toolchain.txt names no package") || out.Len() != 0 {
		t.Errorf("exit %d, stdout %q, stderr %q", code, out.String(), errb.String())
	}
}

func TestMainExitsWithTheRunStatus(t *testing.T) {
	oldExit, oldArgs := osExit, os.Args
	t.Cleanup(func() { osExit, os.Args = oldExit, oldArgs })
	got := -1
	osExit = func(c int) { got = c }
	os.Args = []string{"seedlist"}
	main()
	if got != 1 {
		t.Errorf("a run without --overlay exited %d, want 1", got)
	}
}
