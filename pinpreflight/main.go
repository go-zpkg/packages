// pinpreflight refuses a dispatch of build.yml, in `preflight` and before any
// runner-hour is spent, when a version the dispatch is about to build has no
// sha256 pin in the overlay it is read from.
//
//	go run ./pinpreflight --zpkb <zpkb> --pantry <dir> --overlay <dir> --work <new dir>
//
// ⛔⛔ WHY IT EXISTS. Seed pass 1w (run 47079747923) compiled for 4h30 and then
// failed on
//
//	curl.se/ca-certs 2026.12.03: sha256 is pinned for 2026.11.05 but not for
//	2026.12.03, which is the version being built — pin it or remove the others
//
// and pass 1u had failed the same way on openssl.org 3.5.10. A recipe that
// pins `distributable.sha256` is FAIL-CLOSED (build.PinnedDigest): upstream
// published a newer version, the overlay did not pin it, and the builder
// refuses it — at the moment it reaches that project, hours into the run. The
// answer was knowable from the inputs alone.
//
// THE JUDGE IS ZPKB'S, NOT OURS: `zpkb lint --check-newest-pinned` asks
// versions.Resolve for the newest version and build.PinnedDigest (the function
// the builder calls) for its pin. This program only decides WHICH recipes it
// is asked about: the closure of what the dispatch builds, because lint judges
// every recipe of a tree and an unrelated drift must not refuse this dispatch
// (go-zpkg/zpkb#563 is the same complaint from recipes' CI).
//
// WHAT IS JUDGED, AND WHAT IS NOT. "Newest" is the version the dispatch builds
// only when nothing narrows it, so the gate stands down — and says so — for
// `lock`, `versions`, `mirror_from` and `test_only`, and does not judge a
// project requested with its own `@constraint`. It judges the NEWEST version
// only: that is what max_versions=1 builds and what a consumer's "*" resolves.
//
// A gate that cannot judge is not a pass: a closure or a lint that did not
// answer exits 2 and refuses the dispatch.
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
	"strings"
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

// The filesystem seams exist so a test can ENTER the failure arms of stage:
// this repository's coverage gate is 100 %.
var (
	osExit    = os.Exit
	mkdirAll  = os.MkdirAll
	writeFile = os.WriteFile
)

func main() { osExit(run(os.Args[1:], os.Getenv, os.Stdout, os.Stderr)) }

// projectName is a recipe path as zpkb prints it. Anything else is refused
// before it is joined to a directory.
var projectName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*(/[A-Za-z0-9][A-Za-z0-9._+-]*)*$`)

func validProject(p string) bool { return projectName.MatchString(p) && !strings.Contains(p, "..") }

func run(argv []string, getenv func(string) string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("pinpreflight", flag.ContinueOnError)
	fs.SetOutput(stderr)
	zpkb := fs.String("zpkb", "", "path to the zpkb binary (required)")
	pantry := fs.String("pantry", "", "pantry checkout the closure is walked in (required)")
	overlay := fs.String("overlay", "", "go-zpkg/recipes checkout at overlay_ref (required)")
	overrides := fs.String("overrides", "overrides", "directory of logical overrides")
	recipesFile := fs.String("recipes-file", "recipes.txt", "the project list a dispatch with a blank `recipes` builds")
	platform := fs.String("platform", "linux/x86-64", "target os/arch of the closure")
	work := fs.String("work", "", "a directory that does NOT exist yet, where the judged recipes are staged (required)")
	if err := fs.Parse(argv); err != nil {
		return 2
	}
	if *zpkb == "" || *pantry == "" || *overlay == "" || *work == "" {
		fmt.Fprintln(stderr, "pinpreflight: --zpkb, --pantry, --overlay and --work are all required")
		return 2
	}

	if why := standDown(getenv); why != "" {
		fmt.Fprintf(stdout, "pinpreflight: not judged — %s\n", why)
		return 0
	}

	names, constrained, err := requested(getenv("IN_RECIPES"), *recipesFile)
	if err != nil {
		fmt.Fprintln(stderr, "pinpreflight:", err)
		return 2
	}
	scope := names
	held := map[string]bool{}
	if getenv("IN_NO_CLOSURE") == "" {
		// The RUNTIME closure, as the factory walks it (no --build: a build
		// dependency the factory never builds must not refuse a dispatch).
		base := []string{"closure", "--recipe-dir", *pantry, "--overlay", *overlay,
			"--overrides", *overrides, "--platform", *platform}
		out, errOut, code := runCmd(*zpkb, append(append([]string{}, base...), names...)...)
		if code != 0 {
			fmt.Fprintf(stderr, "pinpreflight: zpkb closure exited %d — the closure was not read, so no pin was judged:\n%s\n", code, errOut)
			return 2
		}
		scope = strings.Fields(out)
		// A project a dependent pins to a version line is built at the newest
		// version satisfying it, not at the newest one, which is all lint asks
		// about: it is not judged. A REQUESTED project is held to its dependents
		// only under pin_to_dependents.
		out, errOut, code = runCmd(*zpkb, append(append([]string{}, base[:1]...), append([]string{"--constraints=true"}, append(base[1:], names...)...)...)...)
		if code != 0 {
			fmt.Fprintf(stderr, "pinpreflight: zpkb closure --constraints exited %d — the constraints were not read, so no pin was judged:\n%s\n", code, errOut)
			return 2
		}
		root := map[string]bool{}
		for _, n := range names {
			root[n] = true
		}
		for _, line := range strings.Split(out, "\n") {
			if line == "" || line[0] == ' ' || line[0] == '\t' {
				continue
			}
			p := strings.TrimSpace(line)
			if !validProject(p) {
				fmt.Fprintf(stderr, "pinpreflight: zpkb closure --constraints printed %q, which is not a project name\n", p)
				return 2
			}
			if !root[p] || getenv("IN_PIN_TO_DEPENDENTS") != "" {
				held[p] = true
			}
		}
	}
	var projects, skipped []string
	for _, p := range scope {
		if !validProject(p) {
			fmt.Fprintf(stderr, "pinpreflight: zpkb closure printed %q, which is not a project name\n", p)
			return 2
		}
		switch {
		case constrained[p]:
		case held[p]:
			skipped = append(skipped, p)
		default:
			projects = append(projects, p)
		}
	}
	if len(skipped) > 0 {
		fmt.Fprintf(stdout, "pinpreflight: not judged, built at the version their dependents require rather than the newest: %s\n", strings.Join(skipped, " "))
	}

	staged, err := stage(*overlay, *work, projects)
	if err != nil {
		fmt.Fprintln(stderr, "pinpreflight:", err)
		return 2
	}
	if staged == 0 {
		fmt.Fprintf(stdout, "pinpreflight: %d project(s) in the closure, none pins a sha256 in the overlay — nothing to judge\n", len(projects))
		return 0
	}

	out, errOut, code := runCmd(*zpkb, "lint", "--dir", *work, "--check-newest-pinned", "--strict-resolve")
	fmt.Fprint(stdout, out)
	switch code {
	case 0:
		fmt.Fprintf(stdout, "pinpreflight: %d recipe(s) of %d project(s) judged, every newest version is pinned\n", staged, len(projects))
		return 0
	case 1:
		fmt.Fprint(stderr, errOut)
		fmt.Fprintf(stderr, "pinpreflight: REFUSED — zpkb lint failed on the lines above. For a missing pin, the builder would refuse that version hours in (seed pass 1w, 4h30): "+
			"pin it in go-zpkg/recipes and pass that SHA as overlay_ref, or narrow the dispatch with `versions` or `lock`.\n")
		return 1
	default:
		fmt.Fprintf(stderr, "pinpreflight: zpkb lint exited %d — it did not judge:\n%s\n", code, errOut)
		return 2
	}
}

// standDown names the input that makes "the newest version" something other
// than what the dispatch builds, or "" when the gate applies.
func standDown(getenv func(string) string) string {
	switch {
	case getenv("IN_LOCK") != "":
		return "lock builds the versions it pins, not the newest"
	case getenv("IN_VERSIONS") != "":
		return "versions narrows what is built, so the newest may never be built"
	case getenv("IN_MIRROR_FROM") != "":
		return "mirror_from copies artifacts and builds nothing"
	case getenv("IN_TEST_ONLY") != "":
		return "test_only builds nothing"
	}
	return ""
}

// pinnedWord is a `project@=version`, `project@~version` or `project@^version`
// word, the grammar inputcheck admits in `recipes` (the operator is
// load-bearing: a bare version is ambiguous). Each is skipped as constrained.
// The two are held together by inputcheck/testdata/recipe-entries.txt.
var pinnedWord = regexp.MustCompile(`^[A-Za-z0-9._/+-]+@[=~^][A-Za-z0-9][A-Za-z0-9._+-]*$`)

// requested returns the projects the dispatch names (without any @constraint)
// and the set among them that is NOT judged: one with its own `@constraint`
// builds that version, not the newest. A blank `recipes` is the file's list.
func requested(recipes, file string) (names []string, constrained map[string]bool, err error) {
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
	constrained = map[string]bool{}
	for _, w := range words {
		name, _, has := strings.Cut(w, "@")
		if has && !pinnedWord.MatchString(w) {
			return nil, nil, fmt.Errorf("%q is not `project@=version` (or @~, @^)", w)
		}
		names = append(names, name)
		if has {
			constrained[name] = true
		}
	}
	return names, constrained, nil
}

// stage copies the overlay's recipe of each project that has one into a fresh
// tree lint can read, and counts them. A project the overlay does not hold is
// the pantry's alone and pins nothing of ours.
func stage(overlay, work string, projects []string) (int, error) {
	if err := os.Mkdir(work, 0o755); err != nil {
		return 0, err
	}
	n := 0
	for _, p := range projects {
		body, err := os.ReadFile(filepath.Join(overlay, "projects", p, "package.hcl"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return 0, err
		}
		dst := filepath.Join(work, "projects", p)
		if err := mkdirAll(dst, 0o755); err != nil {
			return 0, err
		}
		if err := writeFile(filepath.Join(dst, "package.hcl"), body, 0o644); err != nil {
			return 0, err
		}
		n++
	}
	return n, nil
}
