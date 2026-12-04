// toolchainpreflight refuses a bootstrap=seed dispatch of build.yml, in
// `preflight` and before any runner-hour is spent, when pass 1 would BUILD a
// version of a project that the base toolchain refuses.
//
//	go run ./toolchainpreflight --zpkb <zpkb> --pantry <dir> --overlay <dir>
//
// ⛔⛔ WHY IT EXISTS. Seed pass 1x (run 47180376098) built kernel.org/linux-headers
// 7.3.7, the newest the recipe resolves, for about four hours. go-zpkg/base-toolchain
// asks for `kernel.org/linux-headers = "~7.2"`, and pass 2 takes its whole
// toolchain from what pass 1 published, so it died in its first minute:
//
//	builder: resolve closure: no version of kernel.org/linux-headers satisfies "~7.2"
//	(available: 7.3.7); asked for by ~7.2 (requested)
//
// The answer was in the inputs: the overlay, the roots, max_versions and
// pin_to_dependents say which version pass 1 builds, and the set says what pass
// 2 will accept. pinpreflight judges that a built version has a sha256 pin; this
// judges that it is a version the toolchain can use. Same defect class, same
// place: a pass that only the NEXT pass finds useless.
//
// WHAT IS READ, AND FROM WHOM. Nothing about versions is decided here.
//
//   - the versions a project resolves to: `zpkb versions --recipe` (newest first);
//   - which of them the dispatch builds: `zpkb closure --pins`, the constraints
//     its dependents place on it, which the factory holds a closure-only
//     project to always and a REQUESTED one to under pin_to_dependents, and
//     max_versions, which keeps the newest N;
//   - what the toolchain asks of a project: the `members` of the set (the
//     part `zpkb closure --constraints` does not print, because a member is
//     not an edge) and `zpkb closure --constraints` of the set for the rest;
//   - whether a version satisfies a constraint: artifact.Version.Satisfies, the
//     function the factory's own newestSatisfying and the resolver call.
//
// A project is judged when it is in the closure of the dispatch AND the
// toolchain constrains it. It passes when at least one version the dispatch
// builds satisfies EVERY constraint. A gate that cannot judge is not a pass:
// an unreadable recipe, set or closure exits 2.
package main

import (
	"bufio"
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/go-zpkg/artifact"
	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsimple"
)

// runCmd is the seam a test drives. Code is the exit status, and -1 means the
// command never started.
var runCmd = func(name string, args ...string) (stdout, stderr string, code int) {
	var so, se bytes.Buffer
	cmd := exec.Command(name, args...)
	cmd.Stdout, cmd.Stderr = &so, &se
	err := cmd.Run()
	if err == nil {
		return so.String(), se.String(), 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return so.String(), se.String(), ee.ExitCode()
	}
	return so.String(), fmt.Sprint(err), -1
}

var osExit = os.Exit

func main() { osExit(run(os.Args[1:], os.Getenv, os.Stdout, os.Stderr)) }

var projectName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*(/[A-Za-z0-9][A-Za-z0-9._+-]*)*$`)

func validProject(p string) bool { return projectName.MatchString(p) && !strings.Contains(p, "..") }

// ask is one constraint on a project and who wrote it.
type ask struct{ constraint, by string }

func run(argv []string, getenv func(string) string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("toolchainpreflight", flag.ContinueOnError)
	fs.SetOutput(stderr)
	zpkb := fs.String("zpkb", "", "path to the zpkb binary (required)")
	pantry := fs.String("pantry", "", "pantry checkout the closure is walked in (required)")
	overlay := fs.String("overlay", "", "go-zpkg/recipes checkout at overlay_ref (required)")
	overrides := fs.String("overrides", "overrides", "directory of logical overrides")
	recipesFile := fs.String("recipes-file", "recipes.txt", "the project list a dispatch with a blank `recipes` builds")
	platform := fs.String("platform", "linux/x86-64", "target os/arch of the closure")
	set := fs.String("toolchain", "go-zpkg/base-toolchain", "the set pass 2 takes its toolchain from")
	if err := fs.Parse(argv); err != nil {
		return 2
	}
	if *zpkb == "" || *pantry == "" || *overlay == "" {
		fmt.Fprintln(stderr, "toolchainpreflight: --zpkb, --pantry and --overlay are all required")
		return 2
	}
	if getenv("IN_BOOTSTRAP") != "seed" {
		fmt.Fprintln(stdout, "toolchainpreflight: not judged — only bootstrap=seed hands its toolchain to a second pass")
		return 0
	}
	if why := standDown(getenv); why != "" {
		fmt.Fprintf(stdout, "toolchainpreflight: not judged — %s\n", why)
		return 0
	}
	keep, err := maxVersions(getenv("IN_MAX_VERSIONS"))
	if err != nil {
		fmt.Fprintln(stderr, "toolchainpreflight:", err)
		return 2
	}

	roots, rootConstraint, err := requested(getenv("IN_RECIPES"), *recipesFile)
	if err != nil {
		fmt.Fprintln(stderr, "toolchainpreflight:", err)
		return 2
	}
	base := []string{"--recipe-dir", *pantry, "--overlay", *overlay, "--overrides", *overrides, "--platform", *platform}
	zpkbRun := func(what string, args ...string) (string, bool) {
		out, errOut, code := runCmd(*zpkb, args...)
		if code != 0 {
			fmt.Fprintf(stderr, "toolchainpreflight: zpkb %s exited %d — nothing was judged:\n%s\n", what, code, errOut)
			return "", false
		}
		return out, true
	}

	// What the toolchain asks of each project.
	members, err := readMembers(*overlay, *set)
	if err != nil {
		fmt.Fprintln(stderr, "toolchainpreflight:", err)
		return 2
	}
	asks := map[string][]ask{}
	for p, c := range members {
		asks[p] = append(asks[p], ask{c, "a member of " + *set})
	}
	out, ok := zpkbRun("closure --constraints "+*set,
		append(append([]string{"closure", "--constraints=true"}, base...), *set)...)
	if !ok {
		return 2
	}
	if err := parseConstraints(out, asks); err != nil {
		fmt.Fprintln(stderr, "toolchainpreflight:", err)
		return 2
	}

	// What the dispatch builds.
	scope := roots
	pins := map[string]string{}
	if !envBool(getenv("IN_NO_CLOSURE")) {
		out, ok := zpkbRun("closure", append(append([]string{"closure"}, base...), roots...)...)
		if !ok {
			return 2
		}
		scope = strings.Fields(out)
		out, ok = zpkbRun("closure --pins", append(append([]string{"closure", "--pins=true"}, base...), roots...)...)
		if !ok {
			return 2
		}
		if pins, err = parsePins(out); err != nil {
			fmt.Fprintln(stderr, "toolchainpreflight:", err)
			return 2
		}
	}
	isRoot := map[string]bool{}
	for _, r := range roots {
		isRoot[r] = true
	}

	var refused []string
	judged := 0
	for _, p := range scope {
		if !validProject(p) {
			fmt.Fprintf(stderr, "toolchainpreflight: zpkb closure printed %q, which is not a project name\n", p)
			return 2
		}
		wanted := asks[p]
		if len(wanted) == 0 {
			continue
		}
		// A requested project is held to its dependents only under
		// pin_to_dependents; a closure-only one always is.
		var filter []string
		// A project requested with its own `@constraint` builds that, and only
		// that: the factory does not add the dependents' pin to it.
		if c := rootConstraint[p]; c != "" {
			filter = append(filter, c)
		} else if c, has := pins[p]; has && (!isRoot[p] || envBool(getenv("IN_PIN_TO_DEPENDENTS"))) {
			filter = append(filter, c)
		}
		recipe, err := recipePath(*overlay, *pantry, p)
		if err != nil {
			fmt.Fprintln(stderr, "toolchainpreflight:", err)
			return 2
		}
		out, ok := zpkbRun("versions "+p, "versions", "--recipe", recipe)
		if !ok {
			return 2
		}
		built := builtVersions(parseVersions(out), filter, isRoot[p], keep)
		if len(built) == 0 {
			fmt.Fprintf(stderr, "toolchainpreflight: %s resolves no version that its own dependents accept (%s) — the dispatch builds nothing of it, which zpkb refuses on its own\n",
				p, strings.Join(filter, " and "))
			return 2
		}
		judged++
		sort.Slice(wanted, func(i, j int) bool { return wanted[i].by+wanted[i].constraint < wanted[j].by+wanted[j].constraint })
		for _, a := range wanted {
			if !anySatisfies(built, a.constraint) {
				refused = append(refused, fmt.Sprintf("  %s: pass 1 builds %s, and %s asks for %q", p, shown(built), a.by, a.constraint))
			}
		}
	}
	if len(refused) > 0 {
		fmt.Fprintf(stderr, "toolchainpreflight: REFUSED — %d version(s) pass 1 would build are ones %s refuses:\n%s\n", len(refused), *set, strings.Join(refused, "\n"))
		fmt.Fprintf(stderr, "Pass 2 takes its whole toolchain from what pass 1 publishes, so it would fail in its first minute, after hours of pass 1 "+
			"(seed pass 1x, run 47180376098). Cap the recipe in go-zpkg/recipes and pass that SHA as overlay_ref, or request the project as `project@constraint`.\n")
		return 1
	}
	fmt.Fprintf(stdout, "toolchainpreflight: %d project(s) are built here and constrained by %s, every built version satisfies it\n", judged, *set)
	return 0
}

// standDown names the input that makes the built version something other than
// what the overlay resolves to, or "" when the gate applies.
func standDown(getenv func(string) string) string {
	switch {
	case getenv("IN_LOCK") != "":
		return "lock builds the versions it pins"
	case getenv("IN_VERSIONS") != "":
		return "versions narrows what is built"
	case getenv("IN_MIRROR_FROM") != "":
		return "mirror_from copies artifacts and builds nothing"
	case envBool(getenv("IN_TEST_ONLY")):
		return "test_only builds nothing"
	}
	return ""
}

// envBool reads a boolean input as zpkb's own envBool does: blank and the
// strconv false spellings ("0", "false") are off; any other text is on. A
// `!= ""` test would judge test_only=0 as "builds nothing" while the factory
// builds.
func envBool(v string) bool {
	if v == "" {
		return false
	}
	if b, err := strconv.ParseBool(v); err == nil {
		return b
	}
	return true
}

// maxVersions reads the input: blank or 0 is "all" (0 here), otherwise a
// positive integer. Anything else would be guessed at, so it is refused.
func maxVersions(s string) (int, error) {
	if strings.TrimSpace(s) == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 0 {
		return 0, fmt.Errorf("max_versions %q is neither blank nor a non-negative integer", s)
	}
	return n, nil
}

// requested returns the projects the dispatch names and the `@constraint` some
// carry. A blank `recipes` is the file's list.
func requested(recipes, file string) (names []string, constraint map[string]string, err error) {
	words := strings.Fields(recipes)
	if len(words) == 0 {
		f, err := os.Open(file)
		if err != nil {
			return nil, nil, err
		}
		defer f.Close()
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			line, _, _ := strings.Cut(sc.Text(), "#")
			words = append(words, strings.Fields(line)...)
		}
		if err := sc.Err(); err != nil {
			return nil, nil, err
		}
		if len(words) == 0 {
			return nil, nil, fmt.Errorf("%s names no project and `recipes` is blank — nothing to judge is not a pass", file)
		}
	}
	constraint = map[string]string{}
	for _, w := range words {
		name, c, _ := strings.Cut(w, "@")
		if !validProject(name) {
			return nil, nil, fmt.Errorf("%q is not a project name", name)
		}
		names = append(names, name)
		if c != "" {
			constraint[name] = c
		}
	}
	return names, constraint, nil
}

// readMembers reads the `members` of the set from the overlay: the constraint
// each member is asked for with, which no `zpkb closure` output carries.
func readMembers(overlay, set string) (map[string]string, error) {
	if !validProject(set) {
		return nil, fmt.Errorf("--toolchain %q is not a project name", set)
	}
	path := filepath.Join(overlay, "projects", set, "package.hcl")
	var doc struct {
		Members map[string]string `hcl:"members,optional"`
		Remain  hcl.Body          `hcl:",remain"`
	}
	if err := hclsimple.DecodeFile(path, nil, &doc); err != nil {
		return nil, fmt.Errorf("the set %s was not read, so what pass 2 accepts is unknown: %v", set, err)
	}
	if len(doc.Members) == 0 {
		return nil, fmt.Errorf("%s names no member — an empty toolchain agrees with everything", path)
	}
	return doc.Members, nil
}

// parseConstraints reads `zpkb closure --constraints`: a project on a line of
// its own, then `<constraint>   asked by <a>, <b>` indented under it.
func parseConstraints(out string, into map[string][]ask) error {
	proj := ""
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.TrimSpace(line) == "":
		case line[0] != ' ' && line[0] != '\t':
			proj = strings.TrimSpace(line)
			if !validProject(proj) {
				return fmt.Errorf("zpkb closure --constraints printed %q, which is not a project name", proj)
			}
		default:
			c, by, has := strings.Cut(line, " asked by ")
			c = strings.TrimSpace(c)
			if !has || c == "" || proj == "" {
				return fmt.Errorf("zpkb closure --constraints printed %q, which is not `<constraint> asked by <project>`", line)
			}
			into[proj] = append(into[proj], ask{c, "the dependent " + strings.TrimSpace(by)})
		}
	}
	return nil
}

// parsePins reads `zpkb closure --pins`: `project@constraint` per line, with a
// comment for a project whose dependents cannot agree (not decided here).
func parsePins(out string) (map[string]string, error) {
	pins := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		p, c, has := strings.Cut(line, "@")
		if !has || c == "" || !validProject(p) {
			return nil, fmt.Errorf("zpkb closure --pins printed %q, which is not `project@constraint`", line)
		}
		pins[p] = c
	}
	return pins, nil
}

// parseVersions reads `zpkb versions`: the version is the first field.
func parseVersions(out string) []string {
	var vs []string
	for _, line := range strings.Split(out, "\n") {
		if f := strings.Fields(line); len(f) > 0 {
			vs = append(vs, f[0])
		}
	}
	return vs
}

// builtVersions keeps the versions (newest first) that satisfy every filter and
// then, for a requested project, the newest keep of them (0 = all). A
// closure-only project is built at one version: the newest satisfying.
func builtVersions(all, filter []string, requested bool, keep int) []string {
	var out []string
	for _, v := range all {
		if anySatisfiesAll(v, filter) {
			out = append(out, v)
		}
	}
	switch {
	case !requested && len(out) > 1:
		out = out[:1]
	case requested && keep > 0 && len(out) > keep:
		out = out[:keep]
	}
	return out
}

func anySatisfiesAll(v string, cs []string) bool {
	pv := artifact.ParseVer(v)
	for _, c := range cs {
		if !pv.Satisfies(c) {
			return false
		}
	}
	return true
}

func anySatisfies(built []string, c string) bool {
	for _, v := range built {
		if artifact.ParseVer(v).Satisfies(c) {
			return true
		}
	}
	return false
}

// shown lists the versions built, shortened when there are many.
func shown(vs []string) string {
	if len(vs) > 3 {
		return fmt.Sprintf("%s … %s (%d versions)", vs[0], vs[len(vs)-1], len(vs))
	}
	return strings.Join(vs, ", ")
}

// recipePath finds the recipe the factory reads for a project: the overlay's
// before the pantry's.
func recipePath(overlay, pantry, p string) (string, error) {
	for _, dir := range []string{overlay, pantry} {
		for _, name := range []string{"package.hcl", "package.yml"} {
			path := filepath.Join(dir, "projects", p, name)
			if _, err := os.Stat(path); err == nil {
				return path, nil
			}
		}
	}
	return "", fmt.Errorf("no recipe for %s in the overlay or the pantry, so its versions cannot be read", p)
}
