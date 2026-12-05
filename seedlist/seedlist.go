// Package seedlist computes the recipe list a pass-1 seed dispatch must name.
//
// The rule used to exist only as prose in seed/order.txt, and the list was
// typed by hand: pass 1z left out libcxx.llvm.org and died on the first recipe
// that needed it. The list is the UNION of
//
//   - the members of the recipes set go-zpkg/base-toolchain, read at the
//     dispatch's overlay_ref;
//   - the projects the factory injects into every --libc zpkx build
//     (buildscript.ZpkxAmbientProjects, the one list zpkb's scheduler and its
//     FACTORY-AMBIENT-MISSING gate also read);
//   - go.dev, which the seed builds for the Go toolchain.
//
// inputcheck refuses a seed dispatch whose recipes omit one of them, and
// cmd/seedlist prints the list in seed/order.txt order.
package seedlist

import (
	"bufio"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/go-zpkg/zpkb/buildscript"
	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsimple"
)

// ToolchainSet is the recipes set whose members a seed pass builds.
const ToolchainSet = "go-zpkg/base-toolchain"

// Extra are the projects a seed pass builds that are neither members of the
// set nor injected by the factory.
func Extra() []string { return []string{"go.dev"} }

// Members parses the `members` of a set's package.hcl and returns the project
// names, sorted. name is only used in error messages.
func Members(src []byte, name string) ([]string, error) {
	var doc struct {
		Members map[string]string `hcl:"members,optional"`
		Remain  hcl.Body          `hcl:",remain"`
	}
	if err := hclsimple.Decode(name+"/package.hcl", src, nil, &doc); err != nil {
		return nil, fmt.Errorf("the set %s was not read: %v", name, err)
	}
	if len(doc.Members) == 0 {
		return nil, fmt.Errorf("%s names no member: an empty toolchain would require nothing", name)
	}
	out := make([]string, 0, len(doc.Members))
	for m := range doc.Members {
		out = append(out, m)
	}
	sort.Strings(out)
	return out, nil
}

// Union is the set of projects a pass-1 dispatch must name: members, then the
// factory's ambient projects, then Extra, de-duplicated, sorted.
func Union(members []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, group := range [][]string{members, buildscript.ZpkxAmbientProjects(), Extra()} {
		for _, p := range group {
			if !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	sort.Strings(out)
	return out
}

// ReadOrder returns the project names of a seed/order.txt, in order, without
// the `@constraint` some lines carry; comments and blank lines are skipped.
func ReadOrder(r io.Reader) ([]string, error) {
	var out []string
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line, _, _ := strings.Cut(sc.Text(), "#")
		for _, w := range strings.Fields(line) {
			name, _, _ := strings.Cut(w, "@")
			out = append(out, name)
		}
	}
	return out, sc.Err()
}

// InOrder lists required in the order of `order`; a project order.txt does not
// name (go.dev) follows, sorted.
func InOrder(required, order []string) []string {
	want := map[string]bool{}
	for _, p := range required {
		want[p] = true
	}
	var out []string
	for _, p := range order {
		if want[p] {
			out = append(out, p)
			delete(want, p)
		}
	}
	var rest []string
	for p := range want {
		rest = append(rest, p)
	}
	sort.Strings(rest)
	return append(out, rest...)
}

// Missing returns the members of required that recipes (a whitespace-separated
// list, each entry possibly `name@constraint`) does not name, in required's
// order.
func Missing(recipes string, required []string) []string {
	have := map[string]bool{}
	for _, w := range strings.Fields(recipes) {
		name, _, _ := strings.Cut(w, "@")
		have[name] = true
	}
	var out []string
	for _, p := range required {
		if !have[p] {
			out = append(out, p)
		}
	}
	return out
}
