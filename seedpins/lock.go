package main

// The lock is the third thing a seed has to agree with, and nothing read it.
//
// Seed pass 2d (run 49820948507) failed 44 of 44 in every chunk, for three
// reasons that the order checks above cannot see:
//
//	zpkx: no version of gnu.org/gawk satisfies "~5.3" (available: 5.4.2)
//	PLAN FAIL kernel.org/linux-headers 7.2.15: resolve deps: no rsync.samba.org
//	PLAN FAIL llvm.org / libcxx.llvm.org: no cmake.org
//
// The first is the 2026-09-29 failure again (see the package comment): the lock
// pinned gawk 5.4.2 while zpkb's tool environment asks for ~5.3. The other two
// are one defect: pass 2 runs offline from the seed, so every BUILD dependency
// of a pinned project must itself be pinned, and `zpkb lock` walks the runtime
// closure of its roots only.
//
// So --lock refuses a lock where
//
//	(i)  a constrained member of zpkb's base toolchain or of
//	     builder/toolchain.txt (read, never copied) is not pinned, or is pinned
//	     to a version its constraint refuses, or
//	(ii) a build dependency declared by a pinned project's recipe is not pinned,
//	     or a runtime or build dependency it names is pinned to a version the
//	     constraint, reduced at the project's PINNED version, refuses.
//
// These are the cheap checks. The authority is `zpkb plan --lock`, which runs
// pass 2's own planner (build.Runner.Plan) over the lock offline and lists every
// failure; CI runs both, and this one needs no recipe checkout of its own beyond
// the two the lock header names.
//
// (ii) reads recipes as zpkb's closure walk does: a standalone overlay recipe
// alone, otherwise the overlay's fragment and the pantry's recipe with the
// logical overrides applied, both of them.

import (
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/go-zpkg/artifact"
	"github.com/go-zpkg/packages/seedlist"
	"github.com/go-zpkg/zpkb/build"
	"github.com/go-zpkg/zpkb/logical"
	"github.com/go-zpkg/zpkb/pantry"
	"github.com/go-zpkg/zpkb/recipefile"
	"github.com/go-zpkg/zpkb/target"
)

// recipeDirs says where (ii) reads recipes. Overrides may be "".
type recipeDirs struct{ overlay, pantry, overrides string }

// lockProblems returns one line per refusal. It is separate from
// checkLock so a test can hand it a parsed lock.
func lockProblems(l artifact.Lock, sources []toolchainSource, dirs recipeDirs) ([]string, error) {
	pins := map[string]string{}
	for _, p := range l.Pins {
		pins[p.Project] = p.Version
	}
	if len(pins) == 0 {
		return nil, errors.New("the lock pins nothing — an empty lock agrees with everything")
	}

	var wrong []string

	// (i) every constrained toolchain member that is pinned.
	for _, src := range sources {
		cons, err := seedlist.Constrained(src.specs)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", src.name, err)
		}
		for _, proj := range sortedKeys(cons) {
			ver, ok := pins[proj]
			if !ok {
				// A pass injects the toolchain into every build: a member the
				// lock leaves out is one it fetches by the newest version.
				wrong = append(wrong, fmt.Sprintf("  %s is not pinned and %s asks for %q",
					proj, src.name, proj+cons[proj]))
				continue
			}
			holds, err := build.VersionConstraintHolds(cons[proj], ver)
			if err != nil {
				// An entry the check cannot judge is not a pass.
				return nil, fmt.Errorf("%s: constraint of %s on pin %s: %w", src.name, proj, ver, err)
			}
			if !holds {
				wrong = append(wrong, fmt.Sprintf("  %s is pinned to %s and %s asks for %q",
					proj, ver, src.name, proj+cons[proj]))
			}
		}
	}

	// (ii) every build dependency of a pinned project.
	var set *logical.Set
	if dirs.overrides != "" {
		s, err := logical.LoadDir(dirs.overrides)
		if err != nil {
			return nil, err
		}
		set = s
	}
	osn, arch, _ := strings.Cut(l.Platform, "/")
	tgt := target.Target{Platform: osn, Arch: arch}
	for _, proj := range sortedPins(pins) {
		recs, err := recipesOf(set, dirs, proj)
		if err != nil {
			return nil, fmt.Errorf("read the recipe of pinned %s: %w", proj, err)
		}
		missing := map[string]bool{}
		for _, rec := range recs {
			// Reduced at the PINNED version of proj, as a build reads them,
			// runtime and build alike; a dependency the pin does not satisfy
			// is refused by edge.
			for _, k := range []struct {
				name string
				deps map[string]any
			}{{"runtime", rec.Dependencies}, {"build", build.BuildDeps(rec)}} {
				reduced := build.ReduceDepsAt(k.deps, tgt, pins[proj])
				for _, dep := range sortedKeys(reduced) {
					cons := reduced[dep]
					dv, ok := pins[dep]
					switch {
					case dep == proj:
					case !ok:
						if k.name == "build" {
							missing[dep] = true
						}
					case cons == "" || cons == "*":
					case artifact.ParseVer(dv).Raw == "" || !artifact.ParseVer(dv).Satisfies(cons):
						wrong = append(wrong, fmt.Sprintf("  %s %s: %s dependency %s %q is not satisfied by the pinned %s",
							proj, pins[proj], k.name, dep, cons, dv))
					}
				}
			}
		}
		for _, dep := range sortedSet(missing) {
			wrong = append(wrong, fmt.Sprintf("  %s %s has a build dependency on %s, which the lock does not pin\n    add %s to the roots and regenerate",
				proj, pins[proj], dep, dep))
		}
	}
	return wrong, nil
}

// recipesOf reads the recipes zpkb's closure walk reads for proj.
func recipesOf(set *logical.Set, dirs recipeDirs, proj string) ([]*pantry.Recipe, error) {
	// LoadMerged is the recipe as WE build it: a standalone overlay alone,
	// otherwise the overlay's fragment merged over the pantry's recipe with
	// the logical overrides applied.
	r, err := recipefile.LoadMerged(set, dirs.overlay, dirs.pantry, proj)
	if err != nil {
		return nil, err
	}
	return []*pantry.Recipe{r}, nil
}

// checkLock reads the lock and prints the verdict; it returns the exit code.
func checkLock(path string, sources []toolchainSource, dirs recipeDirs, stdout, stderr io.Writer) int {
	l, err := artifact.ReadLock(path)
	if err != nil {
		fmt.Fprintln(stderr, "seedpins:", err)
		return 2
	}
	wrong, err := lockProblems(l, sources, dirs)
	if err != nil {
		fmt.Fprintln(stderr, "seedpins:", path+":", err)
		return 2
	}
	if len(wrong) > 0 {
		fmt.Fprintf(stderr, "%s: %d pin(s) a seed pass 2 would refuse:\n", path, len(wrong))
		for _, w := range wrong {
			fmt.Fprintln(stderr, w)
		}
		return 1
	}
	fmt.Fprintf(stdout, "%s: %d pin(s), each satisfies the toolchain constraints and has every build dependency pinned\n",
		path, len(l.Pins))
	return 0
}

func sortedPins(m map[string]string) []string { return sortedKeys(m) }

func sortedSet(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
