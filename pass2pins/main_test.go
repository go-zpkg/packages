package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// lockOf writes a lock in the REAL shape (lockfile_version and a locked block)
// around the given entries.
func lockOf(t *testing.T, entries string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "lock.hcl")
	body := "lockfile_version = 1\nlocked = {\n" + entries + "}\n"
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func pin(proj, ver string) string {
	return "  \"" + proj + "\" = { version = \"" + ver + "\", spec = \"s\", tag = \"t\" }\n"
}

func gate(args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	c := run(args, &out, &errb)
	return c, out.String(), errb.String()
}

// refused asserts exit code 3, the code, the lock path and each named project.
func refused(t *testing.T, name string, c int, errs string, want ...string) {
	t.Helper()
	if c != 3 {
		t.Fatalf("%s: want exit code 3, got %d\n%s", name, c, errs)
	}
	for _, w := range append([]string{"PASS2-UNPINNED: "}, want...) {
		if !strings.Contains(errs, w) {
			t.Errorf("%s: the refusal lacks %q: %s", name, w, errs)
		}
	}
}

func TestRefusesAnUnpinnedProjectAndNamesIt(t *testing.T) {
	lock := lockOf(t, pin("lz4.org", "1.10.0")+pin("gnu.org/make", "~4.4")+pin("zlib.net", "1.3.2"))

	if c, out, errs := gate(lock, "lz4.org", "zlib.net"); c != 0 || !strings.Contains(out, "every project is pinned exactly") {
		t.Fatalf("every project pinned exactly must pass: %d\n%s%s", c, out, errs)
	}
	c, _, errs := gate(lock, "lz4.org", "gnu.org/make", "tukaani.org/xz")
	refused(t, "range and absent", c, errs, "gnu.org/make", "tukaani.org/xz", lock)
	if strings.Contains(errs, "lz4.org") {
		t.Errorf("a pinned project is named as unpinned: %s", errs)
	}
	// With no recipes, the whole lock is judged (locked dispatch).
	c, _, errs = gate(lock)
	refused(t, "whole lock", c, errs, "gnu.org/make")
	// RECIPES is one whitespace separated argument.
	c, _, errs = gate(lock, "lz4.org  gnu.org/make\nzlib.net")
	refused(t, "one argument list", c, errs, "gnu.org/make")
}

func TestRefusesWhatIsNotOneExactRelease(t *testing.T) {
	// Version-shaped, so ParseLock lets them through: Exact judges them.
	for _, v := range []string{"~1", "~1.2", "1.x", "1.X.3", "x", "latest", "next", "v1.2.3", "1~rc1"} {
		lock := lockOf(t, pin("proj.org/a", v))
		for _, args := range [][]string{{lock, "proj.org/a"}, {lock}} {
			c, _, errs := gate(args...)
			refused(t, "version "+v, c, errs, "no exact pin in ", "proj.org/a")
		}
	}
	// Not even version-shaped: the parser refuses the lock, naming the project.
	for _, v := range []string{"@~1.2", "=", "^4.4", ">=1", "1, 2", ""} {
		lock := lockOf(t, pin("proj.org/a", v))
		for _, args := range [][]string{{lock, "proj.org/a"}, {lock}} {
			c, _, errs := gate(args...)
			refused(t, "version "+v, c, errs, "cannot be read", "proj.org/a")
		}
	}
}

func TestRefusesAKeyThatOnlyEndsLikeTheProject(t *testing.T) {
	for name, entries := range map[string]string{
		"suffix collision": pin("other/lz4.org", "1.10.0"),
		"bare suffix":      pin("xlz4.org", "1.10.0"),
		"prefix":           pin("lz4.org.evil", "1.10.0"),
	} {
		c, _, errs := gate(lockOf(t, entries), "lz4.org")
		refused(t, name, c, errs, "no exact pin in ", "lz4.org")
	}
	// A glob is a name, never expanded: it is absent from the lock.
	c, _, errs := gate(lockOf(t, pin("lz4.org", "1.10.0")), "*")
	refused(t, "glob", c, errs, "no exact pin in ")
}

// The shapes a line matcher misjudged: the version is not the first attribute,
// is split over lines, or is given twice. The parser reads them as HCL.
func TestJudgesTheShapesALineMatcherMisread(t *testing.T) {
	for name, entries := range map[string]string{
		"spec first":         "  \"lz4.org\" = { spec = \"s\", version = \"^1\" }\n",
		"spec first, tilde":  "  \"lz4.org\" = { spec = \"s\", tag = \"t\", version = \"~1\" }\n",
		"multi-line":         "  \"lz4.org\" = {\n    spec = \"s\"\n    version = \"latest\"\n  }\n",
		"multi-line tilde":   "  \"lz4.org\" = {\n    version = \"~1\"\n    spec = \"s\"\n  }\n",
		"duplicate version":  "  \"lz4.org\" = { version = \"1.10.0\", version = \"^1\" }\n",
		"duplicate project":  pin("lz4.org", "1.10.0") + pin("lz4.org", "^1"),
		"no version at all":  "  \"lz4.org\" = { spec = \"s\" }\n",
		"version not string": "  \"lz4.org\" = { version = 1 }\n",
	} {
		for _, args := range [][]string{{lockOf(t, entries), "lz4.org"}, {lockOf(t, entries)}} {
			c, _, errs := gate(args...)
			refused(t, name, c, errs)
		}
	}
	// The same shapes with an exact version pass: it is the version that is judged.
	for name, entries := range map[string]string{
		"spec first": "  \"lz4.org\" = { spec = \"s\", version = \"1.10.0\" }\n",
		"multi-line": "  \"lz4.org\" = {\n    spec = \"s\"\n    version = \"1.10.0\"\n  }\n",
	} {
		if c, out, errs := gate(lockOf(t, entries), "lz4.org"); c != 0 {
			t.Errorf("%s: an exact pin must pass: %d\n%s%s", name, c, out, errs)
		}
	}
}

func TestRefusesAMissingEmptyOrUnreadableLock(t *testing.T) {
	c, _, errs := gate("")
	refused(t, "no lock named", c, errs, "names no lock")
	c, _, errs = gate(filepath.Join(t.TempDir(), "absent.hcl"), "lz4.org")
	refused(t, "lock absent", c, errs, "no lock at")

	for name, body := range map[string]string{
		"empty file":      "",
		"no locked block": "lockfile_version = 1\n",
		"empty locked":    "lockfile_version = 1\nlocked = {\n}\n",
		"not hcl":         "this is { not hcl",
		"bad project":     "lockfile_version = 1\nlocked = {\n  \"a b\" = { version = \"1.0\" }\n}\n",
	} {
		p := filepath.Join(t.TempDir(), "x.hcl")
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		c, _, errs := gate(p, "lz4.org")
		refused(t, name, c, errs, p)
		c, _, errs = gate(p)
		refused(t, name+", no project named", c, errs, p)
	}
}

func TestAFullLockOfExactPinsPasses(t *testing.T) {
	lock := lockOf(t, pin("lz4.org", "1.10.0")+pin("zlib.net", "1.3.2")+
		pin("gnu.org/make", "4.4.1-rc.2+b5")+pin("tukaani.org/xz", "5.6.3")+pin("openssl.org", "2023.10.25.06.33.25"))
	for _, args := range [][]string{
		{lock},
		{lock, "lz4.org zlib.net", "gnu.org/make", "tukaani.org/xz"},
		{lock, "lz4.org  zlib.net\ngnu.org/make tukaani.org/xz openssl.org"},
		{lock, ""},
	} {
		c, out, errs := gate(args...)
		if c != 0 || !strings.Contains(out, "every project is pinned exactly in "+lock) || errs != "" {
			t.Fatalf("%q: a full lock of exact pins must pass: %d\n%s%s", args, c, out, errs)
		}
	}
}

func TestUsageErrorIsNotARefusal(t *testing.T) {
	if c, _, _ := gate(); c != 1 {
		t.Errorf("no argument: want exit code 1 (a usage error, never 3), got %d", c)
	}
}

func TestMainExitsWithTheGateCode(t *testing.T) {
	oldExit, oldArgs := osExit, os.Args
	t.Cleanup(func() { osExit, os.Args = oldExit, oldArgs })
	got := -1
	osExit = func(c int) { got = c }
	os.Args = []string{"pass2pins", filepath.Join(t.TempDir(), "absent.hcl")}
	main()
	if got != 3 {
		t.Fatalf("main must exit with the refusal code 3, got %d", got)
	}
}
