// Command standalonegate refuses a bootstrap whose recipes are read from the
// pantry.
//
// The bootstrap builds two sets: pass 1 (the recipes recorded in
// seed/pass1-recipes.txt; the build.yml `recipes` input is still given by hand,
// so the file is a record to keep in step, not yet what the dispatch reads) and
// pass 2 (the roots of locks/seed-pass2.lock.hcl). CI runs both on the trees the
// lock pins (the `*-at-lock` checkouts), so the verdict does not move with upstream.
// Each must be 100% STANDALONE: every project of its build closure has a recipe
// of OUR OWN in the overlay, none resolves only because the pkgxdev/pantry is
// merged underneath (a "fragment"), none is absent from the overlay
// (go-zpkg/packages#431).
//
// The judge is zpkb itself, never a copy of its rule:
//
//	zpkb closure --build --require-standalone --platform P ...
//
// prints
//
//	closure: N project(s); S standalone in the overlay, F fragment(s), A absent from it
//
// and the gate demands N > 0, S == N, F == 0, A == 0 for every platform. It
// FAILS CLOSED: an unreadable or empty list, a zpkb that does not run, an output
// without exactly that line, an empty closure, or a closure smaller than the
// list it was asked about is a refusal that names its cause, never a pass.
//
//	standalonegate --zpkb <path> --pass1 seed/pass1-recipes.txt \
//	    --lock locks/seed-pass2.lock.hcl --pantry P --overlay O --overrides overrides
//
// Exit 3 on a refusal (the `::error::` lines name each cause), 1 on a usage error.
package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-zpkg/artifact"
	"github.com/spf13/cobra"
)

// exitRefused is the exit code of a refusal.
const exitRefused = 3

var osExit = os.Exit

// defaultPlatforms are the platforms the bootstrap is built for.
var defaultPlatforms = []string{"linux/x86-64", "linux/aarch64", "darwin/aarch64"}

func main() { osExit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	code := 0
	cmd := RootCmd(&code)
	cmd.SetArgs(args)
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)
	if err := cmd.Execute(); err != nil && code == 0 {
		code = 1
	}
	return code
}

// closureRunner runs `zpkb closure` for one platform and names, returning its
// stdout and stderr. It is a seam so tests do not need zpkb.
type closureRunner func(platform string, names []string) (stdout, stderr string, err error)

// RootCmd is the command; *code receives exitRefused on a refusal.
func RootCmd(code *int) *cobra.Command {
	var zpkb, pass1, lock, pantry, overlay, overrides string
	var platforms []string
	cmd := &cobra.Command{
		Use:          "standalonegate --zpkb <path> --pass1 <file> --lock <lock> --pantry <dir> --overlay <dir>",
		Short:        "refuse a bootstrap closure that is not 100% standalone in our overlay",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if zpkb == "" || pass1 == "" || lock == "" || pantry == "" || overlay == "" {
				return errors.New("--zpkb, --pass1, --lock, --pantry and --overlay are all required")
			}
			run := execRunner(zpkb, pantry, overlay, overrides)
			problems := judgeAll(pass1, lock, platforms, run)
			if len(problems) > 0 {
				for _, p := range problems {
					fmt.Fprintf(cmd.ErrOrStderr(), "::error::%s\n", p)
				}
				*code = exitRefused
				return errors.New("BOOTSTRAP-NOT-STANDALONE")
			}
			fmt.Fprintf(cmd.OutOrStdout(), "bootstrap closure is 100%% standalone for %s\n", strings.Join(platforms, ", "))
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&zpkb, "zpkb", "", "path of the zpkb binary (a pinned release)")
	f.StringVar(&pass1, "pass1", "", "file listing the pass-1 recipes (seed/pass1-recipes.txt)")
	f.StringVar(&lock, "lock", "", "the pass-2 lock whose roots are judged")
	f.StringVar(&pantry, "pantry", "", "pantry checkout (--recipe-dir)")
	f.StringVar(&overlay, "overlay", "", "overlay checkout (go-zpkg/recipes)")
	f.StringVar(&overrides, "overrides", "", "overrides directory")
	f.StringSliceVar(&platforms, "platform", defaultPlatforms, "target os/arch, repeatable")
	return cmd
}

// execRunner runs the real zpkb.
func execRunner(zpkb, pantry, overlay, overrides string) closureRunner {
	return func(platform string, names []string) (string, string, error) {
		args := []string{"closure", "--build", "--require-standalone", "--platform", platform,
			"--recipe-dir", pantry, "--overlay", overlay}
		if overrides != "" {
			args = append(args, "--overrides", overrides)
		}
		args = append(args, names...)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		c := exec.CommandContext(ctx, zpkb, args...)
		var so, se bytes.Buffer
		c.Stdout, c.Stderr = &so, &se
		err := c.Run()
		return so.String(), se.String(), err
	}
}

// judgeAll returns one line per refusal for pass 1 and pass 2 on every platform.
func judgeAll(pass1, lock string, platforms []string, run closureRunner) []string {
	var problems []string
	if len(platforms) == 0 {
		return []string{"BOOTSTRAP-NO-PLATFORM: no platform to judge"}
	}
	sets := []struct{ label string }{{"pass 1 (" + pass1 + ")"}, {"pass 2 roots (" + lock + ")"}}
	lists := make([][]string, 2)
	var err error
	if lists[0], err = readRecipeList(pass1); err != nil {
		problems = append(problems, "BOOTSTRAP-LIST-UNREAD: "+sets[0].label+": "+err.Error())
	}
	if lists[1], err = readLockRoots(lock); err != nil {
		problems = append(problems, "BOOTSTRAP-LIST-UNREAD: "+sets[1].label+": "+err.Error())
	}
	for i, names := range lists {
		if names == nil {
			continue // already refused above
		}
		for _, p := range platforms {
			if msg := judgeSet(p, names, run); msg != "" {
				problems = append(problems, fmt.Sprintf("%s on %s: %s", sets[i].label, p, msg))
			}
		}
	}
	return problems
}

// readRecipeList reads a recipe list: whitespace separated words, `#` comments
// to the end of the line. An unreadable file or one with no word is an error.
func readRecipeList(path string) ([]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("cannot be read: %w", err)
	}
	var names []string
	for _, line := range strings.Split(string(b), "\n") {
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		names = append(names, strings.Fields(line)...)
	}
	if len(names) == 0 {
		return nil, errors.New("holds no recipe, so there is nothing to judge")
	}
	return names, nil
}

// readLockRoots reads the roots of a lock with artifact's own parser.
func readLockRoots(path string) ([]string, error) {
	l, err := artifact.ReadLock(path)
	if err != nil {
		return nil, fmt.Errorf("cannot be read: %w", err)
	}
	if len(l.Roots) == 0 {
		return nil, errors.New("names no roots, so there is nothing to judge")
	}
	return l.Roots, nil
}

var closureLine = regexp.MustCompile(`(?m)^closure: (\d+) project\(s\); (\d+) standalone in the overlay, (\d+) fragment\(s\), (\d+) absent from it$`)

// split is zpkb's three-way split of a closure.
type split struct{ n, standalone, fragments, absent int }

// parseSplit reads zpkb's summary line; exactly one must be present.
func parseSplit(out string) (split, error) {
	m := closureLine.FindAllStringSubmatch(out, -1)
	if len(m) != 1 {
		return split{}, fmt.Errorf("zpkb printed %d summary lines, want exactly one `closure: N project(s); ...`", len(m))
	}
	var v [4]int
	for i := range v {
		n, err := strconv.Atoi(m[0][i+1])
		if err != nil {
			return split{}, fmt.Errorf("unreadable number %q in zpkb's summary: %w", m[0][i+1], err)
		}
		v[i] = n
	}
	return split{v[0], v[1], v[2], v[3]}, nil
}

// judgeSet returns "" when the closure of names is 100% standalone on platform.
func judgeSet(platform string, names []string, run closureRunner) string {
	if len(names) == 0 {
		return "BOOTSTRAP-LIST-EMPTY: no recipe to judge"
	}
	stdout, stderr, err := run(platform, names)
	if err != nil {
		return "BOOTSTRAP-ZPKB-FAILED: zpkb closure did not succeed: " + err.Error() + clip(stderr)
	}
	// zpkb says nothing on stderr when it read every recipe. A project whose
	// recipe cannot be loaded is only warned about (`closure: skip ...`) and
	// never enters the counts, so a clean-looking summary can hide a missing
	// dependency: any stderr line is a refusal, the project named by zpkb.
	if skipped := stderrLines(stderr); len(skipped) > 0 {
		code := "BOOTSTRAP-STDERR-UNEXPECTED"
		if strings.HasPrefix(skipped[0], "closure: skip") {
			code = "BOOTSTRAP-CLOSURE-SKIPPED"
		}
		return code + ": zpkb wrote to stderr although it succeeded, so a project was not read and is missing from the counts: " + strings.Join(skipped, " | ")
	}
	s, err := parseSplit(stdout)
	if err != nil {
		return "BOOTSTRAP-OUTPUT-UNPARSABLE: " + err.Error() + clip(stdout)
	}
	if s.n == 0 {
		return "BOOTSTRAP-CLOSURE-EMPTY: zpkb reports 0 projects for a list that names " + strconv.Itoa(len(names))
	}
	if want := distinctProjects(names); s.n < want {
		return fmt.Sprintf("BOOTSTRAP-CLOSURE-SHORT: zpkb reports %d projects for a list naming %d: a recipe was not read", s.n, want)
	}
	if s.standalone != s.n || s.fragments != 0 || s.absent != 0 {
		return fmt.Sprintf("BOOTSTRAP-NOT-STANDALONE: %d project(s), %d standalone, %d fragment(s), %d absent from the overlay: the bootstrap would read %d recipe(s) from the pantry%s",
			s.n, s.standalone, s.fragments, s.absent, s.n-s.standalone, clip(stderr))
	}
	return ""
}

// knownNotice is the one stderr line zpkb prints on a healthy run: it tells
// that the lock's constrained roots are resolved as roots only (go-zpkg/bk#140).
var knownNotice = regexp.MustCompile(`^closure: \d+ root\(s\) carry a version constraint:`)

// stderrLines returns the non-blank lines of s, trimmed, but for knownNotice.
func stderrLines(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" && !knownNotice.MatchString(l) {
			out = append(out, l)
		}
	}
	return out
}

// distinctProjects counts the projects named, dropping any `@constraint`.
func distinctProjects(names []string) int {
	seen := map[string]bool{}
	for _, n := range names {
		if i := strings.IndexByte(n, '@'); i >= 0 {
			n = n[:i]
		}
		seen[n] = true
	}
	return len(seen)
}

// clip appends the first 2000 bytes of zpkb's own words, which name the culprits.
func clip(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if len(s) > 2000 {
		s = s[:2000] + "..."
	}
	return "\n" + s
}
