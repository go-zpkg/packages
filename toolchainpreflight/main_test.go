package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fake is a runCmd that answers zpkb from a script and records every call.
type fake struct {
	calls [][]string

	constraints string
	closure     string
	pins        string
	versions    map[string]string // by project

	failing string // "constraints", "closure", "pins" or "versions": exits 3
}

func (f *fake) install(t *testing.T) {
	t.Helper()
	old := runCmd
	t.Cleanup(func() { runCmd = old })
	runCmd = func(name string, args ...string) (string, string, int) {
		f.calls = append(f.calls, append([]string{name}, args...))
		kind := args[0]
		switch {
		case kind == "closure" && args[1] == "--constraints=true":
			kind = "constraints"
		case kind == "closure" && args[1] == "--pins=true":
			kind = "pins"
		}
		if kind == f.failing {
			return "", "boom", 3
		}
		switch kind {
		case "constraints":
			return f.constraints, "set: x names 2 member(s)\n", 0
		case "pins":
			return f.pins, "", 0
		case "closure":
			return f.closure, "", 0
		}
		// versions --recipe <path>: the project is the directory's path under projects/.
		recipe := filepath.ToSlash(args[2])
		for p, out := range f.versions {
			if strings.Contains(recipe, "/projects/"+p+"/") {
				return out, "", 0
			}
		}
		return "", "no such recipe in the fake", 1
	}
}

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

const toolchainHCL = `members = {
  "llvm.org" = "*"
    # a comment under a member
  "kernel.org/linux-headers" = "~7.2"
  "zlib.net" = "*"
}
`

// overlayWith writes the set and a recipe for each project named.
func overlayWith(t *testing.T, set string, projects ...string) string {
	t.Helper()
	dir := t.TempDir()
	write := func(rel, body string) {
		p := filepath.Join(dir, "projects", filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go-zpkg/base-toolchain/package.hcl", set)
	for _, p := range projects {
		write(p+"/package.hcl", "# "+p)
	}
	return dir
}

func args(overlay string, extra ...string) []string {
	return append([]string{"--zpkb", "zpkb", "--pantry", "pantry", "--overlay", overlay, "--overrides", "ov"}, extra...)
}

func do(t *testing.T, a []string, e map[string]string) (int, string, string) {
	t.Helper()
	var so, se bytes.Buffer
	code := run(a, env(e), &so, &se)
	return code, so.String(), se.String()
}

var seedEnv = map[string]string{
	"IN_BOOTSTRAP": "seed", "IN_RECIPES": "kernel.org/linux-headers llvm.org",
	"IN_MAX_VERSIONS": "1", "IN_PIN_TO_DEPENDENTS": "1",
}

func withEnv(extra map[string]string) map[string]string {
	m := map[string]string{}
	for k, v := range seedEnv {
		m[k] = v
	}
	for k, v := range extra {
		if v == "" {
			delete(m, k)
		} else {
			m[k] = v
		}
	}
	return m
}

func standard(t *testing.T, versionsHeaders string) (*fake, string) {
	t.Helper()
	f := &fake{
		constraints: "zlib.net\n    1              asked by llvm.org\n    ^1.2.11        asked by curl.se, gnu.org/binutils\n",
		closure:     "zlib.net\nllvm.org\nunconstrained.org/tool\nkernel.org/linux-headers\n",
		pins:        "# perl.org: dependents disagree\nzlib.net@>=1.2.11<2\n",
		versions: map[string]string{
			"kernel.org/linux-headers": versionsHeaders,
			"llvm.org":                 "22.1.0\tx\n21.1.8\tx\n",
			"zlib.net":                 "2.0.0\n1.3.1\tz\n1.2.11\n\n",
		},
	}
	f.install(t)
	return f, overlayWith(t, toolchainHCL, "kernel.org/linux-headers", "llvm.org", "zlib.net")
}

func TestRefusesAVersionTheToolchainRefuses(t *testing.T) {
	// The pass 1x shape: the recipe's newest is 7.3.7, the set asks ~7.2.
	f, ov := standard(t, "7.3.7\tl\n7.3.6\tl\n7.2.15\tl\n")
	code, so, se := do(t, args(ov), withEnv(nil))
	if code != 1 {
		t.Fatalf("code %d, want 1; stdout %q stderr %s", code, so, se)
	}
	for _, want := range []string{"REFUSED", "kernel.org/linux-headers", "pass 1 builds 7.3.7", `a member of go-zpkg/base-toolchain asks for "~7.2"`, "47180376098"} {
		if !strings.Contains(se, want) {
			t.Errorf("stderr lacks %q:\n%s", want, se)
		}
	}
	if strings.Contains(se, "llvm.org") || strings.Contains(se, "zlib.net") {
		t.Errorf("a satisfied project was named:\n%s", se)
	}
	if len(f.calls) == 0 {
		t.Fatal("zpkb was never called")
	}
}

func TestPassesWhenTheRecipeIsCapped(t *testing.T) {
	_, ov := standard(t, "7.2.15\tl\n7.2.14\tl\n")
	code, so, se := do(t, args(ov), withEnv(nil))
	if code != 0 {
		t.Fatalf("code %d, want 0; stderr %s", code, se)
	}
	if !strings.Contains(so, "3 project(s)") {
		t.Errorf("stdout %q does not count the three judged projects", so)
	}
}

func TestADependentConstraintOnANonRootIsJudgedToo(t *testing.T) {
	// zlib.net is closure-only: built at the newest satisfying its dependents
	// (1.3.1, not 2.0.0), and judged against both of its asks.
	f, ov := standard(t, "7.2.15\n")
	f.pins = "zlib.net@>=1.2.11<2\n"
	f.versions["zlib.net"] = "2.0.0\n1.3.1\n"
	f.constraints = "zlib.net\n    ^2             asked by curl.se\n"
	code, _, se := do(t, args(ov), withEnv(nil))
	if code != 1 || !strings.Contains(se, "zlib.net: pass 1 builds 1.3.1, and the dependent curl.se asks for \"^2\"") {
		t.Fatalf("code %d, stderr %s", code, se)
	}
}

func TestARequestedProjectIsHeldToItsDependentsOnlyUnderPinToDependents(t *testing.T) {
	// llvm.org is requested and a dependent pins it to 21.x, which the
	// toolchain's "*" accepts either way; the member ask is the discriminator.
	f, ov := standard(t, "7.2.15\n")
	f.pins = "zlib.net@>=1.2.11<2\nkernel.org/linux-headers@7.3\n"
	// held: no version satisfies 7.3 among the 7.2s -> nothing built -> exit 2.
	code, _, se := do(t, args(ov), withEnv(nil))
	if code != 2 || !strings.Contains(se, "resolves no version that its own dependents accept (7.3)") {
		t.Fatalf("held: code %d, stderr %s", code, se)
	}
	// not held (pin_to_dependents blank): the newest 7.2.15 is built and passes.
	code, _, se = do(t, args(ov), withEnv(map[string]string{"IN_PIN_TO_DEPENDENTS": ""}))
	if code != 0 {
		t.Fatalf("not held: code %d, stderr %s", code, se)
	}
}

func TestMaxVersionsKeepsTheNewestNAndAnyOneMaySatisfy(t *testing.T) {
	f, ov := standard(t, "7.3.7\n7.3.6\n7.2.15\n7.2.14\n")
	// all (blank): 7.2.x is among the versions built, so pass 2 finds one.
	code, _, se := do(t, args(ov), withEnv(map[string]string{"IN_MAX_VERSIONS": ""}))
	if code != 0 {
		t.Fatalf("all: code %d, stderr %s", code, se)
	}
	// two: 7.3.7 and 7.3.6, none satisfies; several are listed shortened.
	code, _, se = do(t, args(ov), withEnv(map[string]string{"IN_MAX_VERSIONS": "2"}))
	if code != 1 || !strings.Contains(se, "pass 1 builds 7.3.7, 7.3.6,") {
		t.Fatalf("two: code %d, stderr %s", code, se)
	}
	// four, all four are built and one satisfies ~7.2, but only 3+ are abbreviated.
	f.versions["kernel.org/linux-headers"] = "7.4.1\n7.3.7\n7.3.6\n7.3.5\n"
	code, _, se = do(t, args(ov), withEnv(map[string]string{"IN_MAX_VERSIONS": "4"}))
	if code != 1 || !strings.Contains(se, "7.4.1 … 7.3.5 (4 versions)") {
		t.Fatalf("four: code %d, stderr %s", code, se)
	}
}

func TestARequestedConstraintNarrowsWhatIsBuilt(t *testing.T) {
	_, ov := standard(t, "7.3.7\n7.2.15\n")
	e := withEnv(map[string]string{"IN_RECIPES": "kernel.org/linux-headers@~7.2 llvm.org zlib.net"})
	if code, _, se := do(t, args(ov), e); code != 0 {
		t.Fatalf("code %d, stderr %s", code, se)
	}
}

func TestNoClosureJudgesTheNamedRootsOnly(t *testing.T) {
	f, ov := standard(t, "7.3.7\n")
	e := withEnv(map[string]string{"IN_NO_CLOSURE": "1"})
	if code, _, se := do(t, args(ov), e); code != 1 {
		t.Fatalf("code %d, stderr %s", code, se)
	}
	for _, c := range f.calls {
		if c[1] == "closure" && c[2] != "--constraints=true" {
			t.Errorf("a closure of the dispatch was read under no_closure: %v", c)
		}
	}
}

// zpkb reads these inputs with strconv.ParseBool semantics: "0" and "false"
// are OFF. A `!= ""` test judged test_only=0 as "builds nothing".
func TestZeroAndFalseAreOff(t *testing.T) {
	for _, off := range []string{"0", "false"} {
		_, ov := standard(t, "7.3.7\n")
		code, so, _ := do(t, args(ov), withEnv(map[string]string{"IN_TEST_ONLY": off}))
		if code != 1 || strings.Contains(so, "not judged") {
			t.Errorf("test_only=%s: code %d, stdout %q (the factory builds, so 7.3.7 must be refused)", off, code, so)
		}
		f, ov := standard(t, "7.2.15\n")
		f.pins = "zlib.net@>=1.2.11<2\nkernel.org/linux-headers@7.3\n"
		if code, _, se := do(t, args(ov), withEnv(map[string]string{"IN_PIN_TO_DEPENDENTS": off})); code != 0 {
			t.Errorf("pin_to_dependents=%s must not hold a requested project: code %d, %s", off, code, se)
		}
		f, ov = standard(t, "7.3.7\n")
		if code, _, _ := do(t, args(ov), withEnv(map[string]string{"IN_NO_CLOSURE": off})); code != 1 {
			t.Errorf("no_closure=%s: code %d", off, code)
		}
		for _, c := range f.calls {
			if c[1] == "closure" && c[2] == "--pins=true" {
				return
			}
		}
		t.Errorf("no_closure=%s read no closure of the dispatch", off)
	}
	if !envBool("yes") || !envBool("1") || envBool("") {
		t.Error("envBool: other text is on, blank is off")
	}
}

func TestAnExplicitConstraintReplacesTheDependentsPin(t *testing.T) {
	// The factory builds `project@c` at c alone; the pin 7.3 would leave nothing.
	f, ov := standard(t, "7.3.7\n7.2.15\n")
	f.pins = "zlib.net@>=1.2.11<2\nkernel.org/linux-headers@7.3\n"
	e := withEnv(map[string]string{"IN_RECIPES": "kernel.org/linux-headers@~7.2 llvm.org"})
	if code, _, se := do(t, args(ov), e); code != 0 {
		t.Fatalf("code %d, stderr %s", code, se)
	}
}

func TestNotJudged(t *testing.T) {
	for name, e := range map[string]map[string]string{
		"not a seed": {"IN_BOOTSTRAP": ""},
		"lock":       {"IN_LOCK": "x"},
		"versions":   {"IN_VERSIONS": "x"},
		"mirror":     {"IN_MIRROR_FROM": "x"},
		"test only":  {"IN_TEST_ONLY": "x"},
	} {
		f, ov := standard(t, "7.3.7\n")
		m := withEnv(e)
		if name == "not a seed" {
			m["IN_BOOTSTRAP"] = "other"
		}
		code, so, _ := do(t, args(ov), m)
		if code != 0 || !strings.Contains(so, "not judged") {
			t.Errorf("%s: code %d, stdout %q", name, code, so)
		}
		if len(f.calls) != 0 {
			t.Errorf("%s: zpkb was called: %v", name, f.calls)
		}
	}
}

func TestUsageErrors(t *testing.T) {
	standard(t, "7.2.15\n")
	ov := overlayWith(t, toolchainHCL, "kernel.org/linux-headers", "llvm.org", "zlib.net")
	if code, _, se := do(t, args(ov, "--nope"), withEnv(nil)); code != 2 || !strings.Contains(se, "nope") {
		t.Errorf("bad flag: code %d, %s", code, se)
	}
	if code, _, se := do(t, []string{"--zpkb", "z"}, withEnv(nil)); code != 2 || !strings.Contains(se, "required") {
		t.Errorf("missing flags: code %d, %s", code, se)
	}
}

func TestInputsThatCannotBeJudged(t *testing.T) {
	_, ov := standard(t, "7.2.15\n")
	cases := []struct {
		name  string
		extra []string
		env   map[string]string
		want  string
	}{
		{"max_versions text", nil, map[string]string{"IN_MAX_VERSIONS": "many"}, "max_versions"},
		{"max_versions negative", nil, map[string]string{"IN_MAX_VERSIONS": "-1"}, "max_versions"},
		{"bad project name", nil, map[string]string{"IN_RECIPES": "../etc"}, "not a project name"},
		{"blank recipes, no file", []string{"--recipes-file", filepath.Join(t.TempDir(), "none")}, map[string]string{"IN_RECIPES": " "}, "no such file"},
		{"bad set name", []string{"--toolchain", "../x"}, nil, "not a project name"},
		{"set missing", []string{"--toolchain", "go-zpkg/absent"}, nil, "was not read"},
	}
	for _, c := range cases {
		code, _, se := do(t, args(ov, c.extra...), withEnv(c.env))
		if code != 2 || !strings.Contains(se, c.want) {
			t.Errorf("%s: code %d, stderr %s", c.name, code, se)
		}
	}
}

func TestARecipesFileIsReadWithItsComments(t *testing.T) {
	_, ov := standard(t, "7.2.15\n")
	list := filepath.Join(t.TempDir(), "recipes.txt")
	os.WriteFile(list, []byte("# header\nkernel.org/linux-headers llvm.org # why\n\nzlib.net\n"), 0o644)
	code, _, se := do(t, args(ov, "--recipes-file", list), withEnv(map[string]string{"IN_RECIPES": ""}))
	if code != 0 {
		t.Fatalf("code %d, stderr %s", code, se)
	}
	empty := filepath.Join(t.TempDir(), "empty.txt")
	os.WriteFile(empty, []byte("# only a comment\n"), 0o644)
	code, _, se = do(t, args(ov, "--recipes-file", empty), withEnv(map[string]string{"IN_RECIPES": ""}))
	if code != 2 || !strings.Contains(se, "not a pass") {
		t.Fatalf("empty: code %d, stderr %s", code, se)
	}
	if code, _, _ := do(t, args(ov, "--recipes-file", t.TempDir()), withEnv(map[string]string{"IN_RECIPES": ""})); code != 2 {
		t.Fatalf("a directory read as a file: code %d", code)
	}
	long := filepath.Join(t.TempDir(), "long.txt")
	os.WriteFile(long, []byte("kernel.org/linux-headers "+strings.Repeat("x", 200000)+"\n"), 0o644)
	if code, _, se := do(t, args(ov, "--recipes-file", long), withEnv(map[string]string{"IN_RECIPES": ""})); code != 2 || !strings.Contains(se, "too long") {
		t.Fatalf("an unreadable list: code %d, %s", code, se)
	}
}

func TestAnEmptySetAgreesWithEverythingAndIsRefused(t *testing.T) {
	standard(t, "7.2.15\n")
	ov := overlayWith(t, "summary = \"x\"\n")
	code, _, se := do(t, args(ov), withEnv(nil))
	if code != 2 || !strings.Contains(se, "names no member") {
		t.Fatalf("code %d, stderr %s", code, se)
	}
}

func TestAZpkbThatDoesNotAnswerIsNotAPass(t *testing.T) {
	for _, failing := range []string{"constraints", "closure", "pins", "versions"} {
		f, ov := standard(t, "7.2.15\n")
		f.failing = failing
		code, _, se := do(t, args(ov), withEnv(nil))
		if code != 2 || !strings.Contains(se, "exited 3") || !strings.Contains(se, "nothing was judged") ||
			strings.Contains(se, "resolves no version") {
			t.Errorf("%s: code %d, stderr %s", failing, code, se)
		}
	}
}

func TestMalformedZpkbOutputIsNotAPass(t *testing.T) {
	cases := []struct {
		name string
		mut  func(f *fake)
		want string
	}{
		{"constraints project", func(f *fake) { f.constraints = "not a project!\n" }, "not a project name"},
		{"constraints line", func(f *fake) { f.constraints = "zlib.net\n    ^1\n" }, "asked by"},
		{"constraints orphan", func(f *fake) { f.constraints = "    ^1   asked by x\n" }, "asked by"},
		{"closure project", func(f *fake) { f.closure = "zlib.net\n../x\n" }, "not a project name"},
		{"pins line", func(f *fake) { f.pins = "zlib.net\n" }, "project@constraint"},
		{"pins empty constraint", func(f *fake) { f.pins = "zlib.net@\n" }, "project@constraint"},
		{"pins project", func(f *fake) { f.pins = "../x@1\n" }, "project@constraint"},
	}
	for _, c := range cases {
		f, ov := standard(t, "7.2.15\n")
		c.mut(f)
		code, _, se := do(t, args(ov), withEnv(nil))
		if code != 2 || !strings.Contains(se, c.want) {
			t.Errorf("%s: code %d, stderr %s", c.name, code, se)
		}
	}
}

func TestARecipeIsFoundInThePantryAndAMissingOneIsRefused(t *testing.T) {
	f, ov := standard(t, "7.2.15\n")
	pantry := t.TempDir()
	// zlib.net's recipe only in the pantry, as package.yml.
	if err := os.Remove(filepath.Join(ov, "projects", "zlib.net", "package.hcl")); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(pantry, "projects", "zlib.net")
	os.MkdirAll(p, 0o755)
	os.WriteFile(filepath.Join(p, "package.yml"), []byte("x"), 0o644)
	a := []string{"--zpkb", "zpkb", "--pantry", pantry, "--overlay", ov, "--overrides", "ov"}
	if code, _, se := do(t, a, withEnv(nil)); code != 0 {
		t.Fatalf("pantry: code %d, stderr %s", code, se)
	}
	found := false
	for _, c := range f.calls {
		if c[1] == "versions" && strings.HasSuffix(c[3], filepath.Join("zlib.net", "package.yml")) {
			found = true
		}
	}
	if !found {
		t.Error("the pantry's package.yml was not the recipe read")
	}
	os.Remove(filepath.Join(p, "package.yml"))
	if code, _, se := do(t, a, withEnv(nil)); code != 2 || !strings.Contains(se, "no recipe for zlib.net") {
		t.Fatalf("missing: code %d, stderr %s", code, se)
	}
}

func TestRealRunCmd(t *testing.T) {
	if so, _, code := runCmd("sh", "-c", "echo out"); code != 0 || so != "out\n" {
		t.Errorf("ok: %q %d", so, code)
	}
	if so, se, code := runCmd("sh", "-c", "echo o; echo e >&2; exit 3"); code != 3 || so != "o\n" || se != "e\n" {
		t.Errorf("failing: %q %q %d", so, se, code)
	}
	if _, se, code := runCmd(filepath.Join(t.TempDir(), "absent")); code != -1 || se == "" {
		t.Errorf("never started: %q %d", se, code)
	}
}

func TestMainExitsWithRunsCode(t *testing.T) {
	oldExit, oldArgs := osExit, os.Args
	t.Cleanup(func() { osExit, os.Args = oldExit, oldArgs })
	got := -1
	osExit = func(c int) { got = c }
	os.Args = []string{"toolchainpreflight"}
	main()
	if got != 2 {
		t.Fatalf("exit %d, want 2 (required flags missing)", got)
	}
}
