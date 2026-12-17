// Command seedpins checks that the seed order pins every base-toolchain
// member zpkb constrains, to the constraint zpkb itself states.
//
// The seed reached 77 of 77 on 2026-09-29 and was not a usable toolchain.
// The first attempt to build anything on top of it without --bootstrap died
// before it compiled a line:
//
//	pkgx: no version of gnu.org/gawk satisfies "~5.3" (available: 1)
//
// The seed had built gawk 5.4.1 — the newest — and zpkb pins the base
// toolchain to ~5.3 ON PURPOSE, because 5.4.1 mishandles autoconf's
// option-resolution scripts: 186 `/*#undef` where 5.3.2 writes 202
// `#define`, so a libpng built under it would be a libpng with no features
// (see zpkb's build.ToolchainGawk). The seed order names projects and not
// versions, so it took the latest and nothing said otherwise.
//
// "Complete" answered the wrong question. Every project in the order was
// published, and the one thing the order exists to produce — a toolchain
// other builds can use — did not work.
//
// The constraint is READ FROM zpkb, never copied. A second copy of "~5.3" in
// this repository would be right until zpkb moved, and then wrong silently,
// which is the same failure one layer up.
//
// # Two sources of constraints, and this check only read one
//
// The same defect happened again on 2026-10-04, one toolchain over. The
// SOVEREIGN rootfs is staged from builder/toolchain.txt, which pinned
// kernel.org/linux-headers@~7.1. The seed order names the project with no
// version, built 7.2.8 — the newest — and the first sovereign build on s390x
// died in 22 seconds:
//
//	builder: resolve closure: no version of kernel.org/linux-headers
//	satisfies "~7.1" (available: 1)
//
// Exactly the shape this command exists to refuse, and it passed, because it
// compared the order against zpkb's base toolchain alone. builder/toolchain.txt
// is the other list a seed has to satisfy and nothing was reading it.
//
// So both are read, and each refusal names WHICH list asks. A check aimed at
// one of two sources is worse than none: it reports agreement.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/go-zpkg/zpkb/build"
)

// osExit is a seam so a test can exercise main without ending the process,
// as overlaycheck does in this repository.
var osExit = os.Exit

func main() {
	// Its own FlagSet rather than the global one: a test that calls main()
	// twice would otherwise redefine a registered flag and panic.
	fs := flag.NewFlagSet("seedpins", flag.ContinueOnError)
	order := fs.String("order", "seed/order.txt", "the seed build order")
	builderTC := fs.String("builder-toolchain", "builder/toolchain.txt",
		"the sovereign rootfs toolchain list; \"\" to check zpkb's alone")
	lockPath := fs.String("lock", "", "also check this lock: pins satisfy the toolchain, build dependencies are pinned")
	pantryDir := fs.String("pantry", "", "with --lock: the pantry's projects directory root (zpkb -recipe-dir)")
	overlayDir := fs.String("overlay", "", "with --lock: the recipes overlay (zpkb -overlay)")
	overridesDir := fs.String("overrides", "", "with --lock: the logical overrides directory (zpkb -overrides)")
	if err := fs.Parse(os.Args[1:]); err != nil {
		osExit(2)
		return
	}
	sources := []toolchainSource{{"zpkb's base toolchain", build.BaseToolchain()}}
	if *builderTC != "" {
		specs, err := readBuilderToolchain(*builderTC)
		if err != nil {
			fmt.Fprintln(os.Stderr, "seedpins:", err)
			osExit(2)
			return
		}
		sources = append(sources, toolchainSource{*builderTC, specs})
	}
	code := run(*order, sources, os.Stdout, os.Stderr)
	if *lockPath != "" {
		dirs := recipeDirs{overlay: *overlayDir, pantry: *pantryDir, overrides: *overridesDir}
		if c := checkLock(*lockPath, sources, dirs, os.Stdout, os.Stderr); c > code {
			code = c
		}
	}
	osExit(code)
}

// toolchainSource is a list of pkgspecs and the name to blame when one of
// them disagrees with the order. The name is in the message because the two
// lists are maintained by different people for different reasons, and
// "the toolchain asks for ~7.1" sends the reader to the wrong file half the
// time.
type toolchainSource struct {
	name  string
	specs []string
}

// readBuilderToolchain parses builder/toolchain.txt into pkgspecs.
//
// That file's form is `project[@constraint]  # why it is here`, one per line,
// with comments that run to the end of the line AND onto lines of their own.
// zpkb's base toolchain writes the pkgspec form instead (`gnu.org/gawk~5.3`),
// so the `@` comes off here and the rest of this command compares one shape.
func readBuilderToolchain(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return parseBuilderToolchain(f, path)
}

// parseBuilderToolchain is readBuilderToolchain over an open reader, for the
// same reason parseOrder exists: a scanner error that went unchecked would
// turn a truncated toolchain into a shorter one, and this check into
// agreement.
func parseBuilderToolchain(r io.Reader, path string) ([]string, error) {
	var out []string
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := sc.Text()
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		out = append(out, strings.Replace(line, "@", "", 1))
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s names no package — an empty toolchain agrees with everything", path)
	}
	return out, nil
}

// run takes the toolchain rather than fetching it, for the same reason
// constrainedToolchain does: the refusal below is about a malformed entry,
// and a refusal that cannot be reached is one nobody has read.
func run(orderPath string, sources []toolchainSource, stdout, stderr io.Writer) int {
	named, err := readOrder(orderPath)
	if err != nil {
		fmt.Fprintln(stderr, "seedpins:", err)
		return 2
	}

	var wrong []string
	total := 0
	// askedBy records which source first constrained a project, so two lists
	// demanding different versions of one package is itself reported. It
	// cannot happen today — zpkb constrains gawk and perl, builder/toolchain.txt
	// constrains linux-headers — and it is the next thing to go wrong when
	// someone pins the same package twice, in two files, for two reasons.
	askedBy := map[string]toolchainSource{}
	want := map[string]string{}
	for _, src := range sources {
		pinned, err := constrainedToolchain(src.specs)
		if err != nil {
			fmt.Fprintf(stderr, "seedpins: %s: %v\n", src.name, err)
			return 2
		}
		total += len(pinned)
		for _, proj := range sortedKeys(pinned) {
			if prev, dup := want[proj]; dup && prev != pinned[proj] {
				wrong = append(wrong, fmt.Sprintf("  %s is constrained twice and differently: %s asks for %q, %s asks for %q",
					proj, askedBy[proj].name, proj+prev, src.name, proj+pinned[proj]))
				continue
			}
			want[proj], askedBy[proj] = pinned[proj], src
		}
	}

	for _, proj := range sortedKeys(want) {
		w := want[proj]
		got, present := named[proj]
		switch {
		case !present:
			// Not a failure: the order need not build every toolchain member
			// (a machine may already have one). It is only wrong to build a
			// member and build a version the toolchain refuses.
			continue
		case got != w:
			wrong = append(wrong, fmt.Sprintf("  %s is in the order as %q and %s asks for %q\n    write: %s",
				proj, spec(proj, got), askedBy[proj].name, proj+w, spec(proj, w)))
		}
	}
	if len(wrong) > 0 {
		fmt.Fprintf(stderr, "%d seed order entr(y/ies) would build a toolchain version the toolchain refuses:\n", len(wrong))
		for _, w := range wrong {
			fmt.Fprintln(stderr, w)
		}
		return 1
	}
	fmt.Fprintf(stdout, "%d constrained toolchain member(s) across %d list(s), every one the order builds is pinned as asked\n",
		total, len(sources))
	return 0
}

// constrainedToolchain maps each base-toolchain project that carries a
// constraint onto it. A member with no constraint is not this check's
// business: any version of gnu.org/m4 will do, and saying so in the order
// would be a pin nobody asked for.
//
// It takes the list rather than calling build.BaseToolchain itself, so the
// refusal below can be exercised. That refusal guards against a zpkb entry
// that is a bare constraint with no project — it cannot happen today, and a
// check that cannot be tested is a check nobody has read.
func constrainedToolchain(toolchain []string) (map[string]string, error) {
	out := map[string]string{}
	for _, s := range toolchain {
		proj := build.SpecProject(s)
		if proj == s {
			continue
		}
		if proj == "" {
			return nil, fmt.Errorf("base toolchain entry %q has no project", s)
		}
		out[proj] = strings.TrimPrefix(s, proj)
	}
	return out, nil
}

// readOrder maps each project the order names onto its constraint, "" when
// it names none.
//
// The order's form is `project@constraint`, with the `@` and the operator
// AFTER it — `gnu.org/gawk@~5.3`. That is not a cosmetic choice: zpkb's own
// readOrder cuts a line at the first `@` and splitPin does the same for a
// dispatch, so `gnu.org/gawk~5.3` would be read as a PROJECT of that name
// and the closure gate would look for a recipe nobody has. The base
// toolchain writes the pkgspec form (`gnu.org/gawk~5.3`) instead, so the
// two are compared after the `@` is taken off.
func readOrder(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return parseOrder(f, path)
}

// parseOrder is readOrder over an open reader, so a reader that FAILS
// mid-file can be given to it. A scanner error that went unchecked would
// turn a truncated order into a shorter one and this check into agreement.
func parseOrder(r io.Reader, name string) (map[string]string, error) {
	out := map[string]string{}
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		proj := build.SpecProject(line)
		out[proj] = strings.TrimPrefix(strings.TrimPrefix(line, proj), "@")
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s names no project — an empty order agrees with everything", name)
	}
	return out, nil
}

// spec renders a project and its constraint the way the ORDER writes it, so
// the message shows the line to write rather than describing it.
func spec(proj, constraint string) string {
	if constraint == "" {
		return proj + " (no pin)"
	}
	return proj + "@" + constraint
}

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
