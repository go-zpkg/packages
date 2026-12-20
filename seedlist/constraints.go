package seedlist

import (
	"bufio"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/go-zpkg/packages/builder"
	"github.com/go-zpkg/zpkb/build"
)

// A seed pass builds ONE version of each project, so a project the toolchain
// constrains must be named with that constraint: named bare, the seed builds
// the newest version and the next pass finds nothing it accepts. It happened
// three times (2026-09-29, pass 2d, pass 2f), each time with
//
//	zpkx: no version of gnu.org/gawk satisfies "~5.3" (available: 5.4.2)
//
// The constraints are read from the two lists that state them, never copied.

// Source is a list of pkgspecs (`gnu.org/gawk~5.3`) and the name to blame when
// one of them is not honoured.
type Source struct {
	Name  string
	Specs []string
}

// Constraint is what a toolchain list asks of a project, and which list asks.
type Constraint struct{ Want, AskedBy string }

// ToolchainConstraints maps every project constrained by zpkb's base toolchain
// or by builder/toolchain.txt onto its constraint.
func ToolchainConstraints() (map[string]Constraint, error) {
	specs, err := ParseBuilderToolchain(strings.NewReader(builder.Toolchain), builder.ToolchainPath)
	if err != nil {
		return nil, err
	}
	return MergeConstraints([]Source{
		{"zpkb's base toolchain", build.BaseToolchain()},
		{builder.ToolchainPath, specs},
	})
}

// MergeConstraints is ToolchainConstraints over given lists. Two lists that
// constrain one project differently are an error: no single build serves both.
func MergeConstraints(sources []Source) (map[string]Constraint, error) {
	out := map[string]Constraint{}
	for _, src := range sources {
		cons, err := Constrained(src.Specs)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", src.Name, err)
		}
		projects := make([]string, 0, len(cons))
		for p := range cons {
			projects = append(projects, p)
		}
		sort.Strings(projects)
		for _, p := range projects {
			if prev, dup := out[p]; dup {
				if prev.Want != cons[p] {
					return nil, fmt.Errorf("%s is constrained twice and differently: %s asks for %q, %s asks for %q",
						p, prev.AskedBy, p+prev.Want, src.Name, p+cons[p])
				}
				continue
			}
			out[p] = Constraint{Want: cons[p], AskedBy: src.Name}
		}
	}
	return out, nil
}

// Constrained maps each project of a toolchain list that carries a constraint
// onto it. A member with no constraint is not listed: any version will do.
//
// It takes the list rather than calling build.BaseToolchain itself, so that the
// refusal of an entry with no project can be exercised.
func Constrained(toolchain []string) (map[string]string, error) {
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

// ParseBuilderToolchain reads builder/toolchain.txt: `project[@constraint]`
// lines, `#` comments to the end of the line. The `@` comes off, so that the
// entries have the pkgspec form of zpkb's base toolchain. A read error is
// returned: a truncated toolchain would constrain less and agree with more.
func ParseBuilderToolchain(r io.Reader, path string) ([]string, error) {
	var out []string
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line, _, _ := strings.Cut(sc.Text(), "#")
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, strings.Replace(line, "@", "", 1))
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s names no package — an empty toolchain agrees with everything", path)
	}
	return out, nil
}

// Violations returns one line per entry of recipes (a whitespace-separated
// list of `name[@constraint]`) that names a constrained project without
// honouring its constraint. An entry honours it by repeating it, or by an exact
// `@=V` whose V satisfies it. Anything else is refused, a narrower range
// included: whether one range lies inside another is not judged here.
func Violations(recipes string, cons map[string]Constraint) []string {
	var out []string
	for _, w := range strings.Fields(recipes) {
		name, got, _ := strings.Cut(w, "@")
		c, ok := cons[name]
		if !ok || got == c.Want {
			continue
		}
		if v, exact := strings.CutPrefix(got, "="); exact {
			if holds, err := build.VersionConstraintHolds(c.Want, v); err == nil && holds {
				continue
			}
		}
		out = append(out, fmt.Sprintf("%s: %s asks for %q, write %s@%s", w, c.AskedBy, name+c.Want, name, c.Want))
	}
	return out
}

// Spell writes each project of list as a dispatch must name it, with its
// constraint when it has one.
func Spell(list []string, cons map[string]Constraint) []string {
	out := make([]string, 0, len(list))
	for _, p := range list {
		if c, ok := cons[p]; ok {
			p += "@" + c.Want
		}
		out = append(out, p)
	}
	return out
}
