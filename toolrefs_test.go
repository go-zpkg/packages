package main

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"
	"gopkg.in/yaml.v3"
)

// ⛔ THE PIN OF A CI TOOL IS A go.mod, NOT A SPELLING IN A SHELL LINE.
//
// `wfaudit --fix` (go-fleettools/fleettools#514) moved every `go install
// pkg@version` and `go run pkg@version` of these workflows into a side module
// under tools/<name>/, so Renovate and `go mod verify` see the pin and go.sum
// holds its checksum. A workflow step now reads
//
//	go -C "${{ github.workspace }}/tools/<name>" install <pkg>
//	"$(go -C "${{ github.workspace }}/tools/<name>" tool -n <pkg>)" ...
//
// and the version lives in tools/<name>/go.mod: a `tool <pkg>` directive and the
// `require` of the module that provides <pkg>. The three gates that used to scan
// for `@vX.Y.Z` (dispatchinputs_test.go, installpin_test.go, zpkbpin_test.go)
// read the same references through this file, so none of them can pass by
// reading nothing: each asserts its denominator.

// toolRefRE matches one use of a side module from a workflow line.
var toolRefRE = regexp.MustCompile(`go -C "\$\{\{ github\.workspace \}\}/tools/([A-Za-z0-9._-]+)" (?:install|tool -n) ([A-Za-z0-9][A-Za-z0-9._/-]*)`)

// toolRef is a workflow line's reference to tools/<dir>, for package pkg.
type toolRef struct {
	file string
	job  string
	step string
	dir  string
	pkg  string
}

// resolvedTool is what tools/<dir>/go.mod says pkg is: the module providing it
// and the version that module is required at.
type resolvedTool struct {
	toolRef
	module  string
	version string
}

func (r resolvedTool) tagged() bool {
	return semver.IsValid(r.version) && semver.Prerelease(r.version) == "" && !module.IsPseudoVersion(r.version)
}

// refsInRun returns the references on the lines of one run: block, skipping
// comment lines.
func refsInRun(run string) []toolRef {
	var out []toolRef
	for _, line := range strings.Split(run, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		for _, m := range toolRefRE.FindAllStringSubmatch(line, -1) {
			out = append(out, toolRef{dir: m[1], pkg: m[2]})
		}
	}
	return out
}

// resolveTool reads root/tools/<dir>/go.mod. It refuses a ref whose directory
// is missing, whose go.mod does not declare pkg as a `tool`, that carries a
// `replace` (which would redirect the pinned module), or whose providing module
// is not required.
func resolveTool(root string, ref toolRef) (resolvedTool, error) {
	r := resolvedTool{toolRef: ref}
	p := filepath.Join(root, "tools", ref.dir, "go.mod")
	data, err := os.ReadFile(p)
	if err != nil {
		return r, fmt.Errorf("%s: step %q uses tools/%s but %v", ref.file, ref.step, ref.dir, err)
	}
	f, err := modfile.Parse(p, data, nil)
	if err != nil {
		return r, fmt.Errorf("%s: %v", p, err)
	}
	if len(f.Replace) > 0 {
		return r, fmt.Errorf("%s has a replace directive: the pin would not be what it says", p)
	}
	isTool := false
	for _, tl := range f.Tool {
		if tl.Path == ref.pkg {
			isTool = true
		}
	}
	if !isTool {
		return r, fmt.Errorf("%s: step %q runs %s from tools/%s, whose go.mod has no `tool %s`", ref.file, ref.step, ref.pkg, ref.dir, ref.pkg)
	}
	req := map[string]string{}
	for _, q := range f.Require {
		req[q.Mod.Path] = q.Mod.Version
	}
	for pp := ref.pkg; pp != "." && pp != "/" && strings.Contains(pp, "/"); pp = path.Dir(pp) {
		if v, ok := req[pp]; ok {
			r.module, r.version = pp, v
			return r, nil
		}
	}
	return r, fmt.Errorf("%s: tools/%s/go.mod requires no module providing %s", ref.file, ref.dir, ref.pkg)
}

// workflowToolRefs lists every reference of one workflow, in file order of jobs
// sorted by name and steps in order.
func workflowToolRefs(file string, w workflow) []toolRef {
	var names []string
	for n := range w.Jobs {
		names = append(names, n)
	}
	sort.Strings(names)
	var out []toolRef
	for _, n := range names {
		for _, s := range w.Jobs[n].Steps {
			for _, r := range refsInRun(s.Run) {
				r.file, r.job, r.step = file, n, s.Name
				out = append(out, r)
			}
		}
	}
	return out
}

// loadWorkflowFile parses a workflow without a *testing.T.
func loadWorkflowFile(p string) (workflow, error) {
	var w workflow
	b, err := os.ReadFile(p)
	if err != nil {
		return w, err
	}
	err = yaml.Unmarshal(b, &w)
	return w, err
}

// resolveAllRefs resolves every reference of every workflow under root.
func resolveAllRefs(root string) (all []resolvedTool, problems []string, err error) {
	dir := filepath.Join(root, ".github", "workflows")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, err
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".yml") {
			continue
		}
		p := filepath.Join(dir, e.Name())
		w, err := loadWorkflowFile(p)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", p, err)
		}
		for _, ref := range workflowToolRefs(p, w) {
			r, err := resolveTool(root, ref)
			if err != nil {
				problems = append(problems, err.Error())
				continue
			}
			all = append(all, r)
		}
	}
	return all, problems, nil
}

// checkoutProblems: every job that references tools/<x> must have run an
// `actions/checkout` with no `path:` and no `ref:` before the first such step,
// and no step before it may switch branches, or tools/<x> is not where `go -C`
// looks (the go-vcs/docs#20 trap).
func checkoutProblems(file string, w workflow) []string {
	var out []string
	var names []string
	for n := range w.Jobs {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		ok := false
		for _, s := range w.Jobs[n].Steps {
			if strings.HasPrefix(s.Uses, "actions/checkout") {
				_, hasPath := s.With["path"]
				_, hasRef := s.With["ref"]
				if !hasPath && !hasRef {
					ok = true
				} else {
					ok = false
				}
			}
			if strings.Contains(s.Run, "git checkout") || strings.Contains(s.Run, "git switch") {
				ok = false
			}
			if len(refsInRun(s.Run)) > 0 && !ok {
				out = append(out, fmt.Sprintf("%s: job %q step %q runs `go -C .../tools/...` where no plain actions/checkout of the pushed ref precedes it "+
					"(a `path:`/`ref:` checkout or a branch switch leaves tools/ elsewhere)", file, n, s.Name))
			}
		}
	}
	return out
}

func writeFile(t *testing.T, p, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestEveryToolReferenceResolvesAndHasItsCheckout(t *testing.T) {
	all, problems, err := resolveAllRefs(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range problems {
		t.Error(p)
	}
	if len(all) < 30 {
		t.Errorf("resolved only %d tool references, the repository has 37 — the scan stopped reading", len(all))
	}
	entries, _ := os.ReadDir(filepath.Join(".github", "workflows"))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".yml") {
			continue
		}
		p := filepath.Join(".github", "workflows", e.Name())
		w, err := loadWorkflowFile(p)
		if err != nil {
			t.Fatal(err)
		}
		for _, pr := range checkoutProblems(p, w) {
			t.Error(pr)
		}
	}
}

// Mutation proof for resolveTool and checkoutProblems.
func TestToolReferenceChecksRefuseTheirViolations(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "tools", "ok", "go.mod"),
		"module x/ok\n\ngo 1.27\n\ntool example.com/m/cmd/t\n\nrequire example.com/m v1.2.3 // indirect\n")
	writeFile(t, filepath.Join(root, "tools", "notool", "go.mod"),
		"module x/notool\n\ngo 1.27\n\nrequire example.com/m v1.2.3 // indirect\n")
	writeFile(t, filepath.Join(root, "tools", "replaced", "go.mod"),
		"module x/replaced\n\ngo 1.27\n\ntool example.com/m/cmd/t\n\nrequire example.com/m v1.2.3 // indirect\n\nreplace example.com/m => ../evil\n")
	writeFile(t, filepath.Join(root, "tools", "norequire", "go.mod"),
		"module x/norequire\n\ngo 1.27\n\ntool example.com/m/cmd/t\n")
	good := toolRef{file: "w.yml", step: "s", dir: "ok", pkg: "example.com/m/cmd/t"}
	r, err := resolveTool(root, good)
	if err != nil || r.module != "example.com/m" || r.version != "v1.2.3" || !r.tagged() {
		t.Fatalf("good ref: %+v, %v", r, err)
	}
	for name, ref := range map[string]toolRef{
		"missing dir": {file: "w.yml", step: "s", dir: "absent", pkg: "example.com/m/cmd/t"},
		"no tool":     {file: "w.yml", step: "s", dir: "notool", pkg: "example.com/m/cmd/t"},
		"replace":     {file: "w.yml", step: "s", dir: "replaced", pkg: "example.com/m/cmd/t"},
		"no require":  {file: "w.yml", step: "s", dir: "norequire", pkg: "example.com/m/cmd/t"},
	} {
		if _, err := resolveTool(root, ref); err == nil {
			t.Errorf("%s: resolveTool accepted it", name)
		}
	}
	pseudo := resolvedTool{version: "v0.129.3-0.20261130203115-29b715e3939b"}
	if pseudo.tagged() {
		t.Error("a pseudo-version counts as a tag")
	}

	const run = "go -C \"${{ github.workspace }}/tools/ok\" install example.com/m/cmd/t"
	wf := func(steps ...wfStep) workflow {
		b, err := yaml.Marshal(map[string]any{"jobs": map[string]any{"j": map[string]any{"steps": steps}}})
		if err != nil {
			t.Fatal(err)
		}
		var w workflow
		if err := yaml.Unmarshal(b, &w); err != nil {
			t.Fatal(err)
		}
		return w
	}
	plain := wfStep{Uses: "actions/checkout@v4"}
	use := wfStep{Name: "install", Run: run}
	if p := checkoutProblems("w.yml", wf(plain, use)); len(p) != 0 {
		t.Errorf("plain checkout refused: %v", p)
	}
	for name, w := range map[string]workflow{
		"no checkout":   wf(use),
		"path checkout": wf(wfStep{Uses: "actions/checkout@v4", With: map[string]any{"path": "src"}}, use),
		"ref checkout":  wf(wfStep{Uses: "actions/checkout@v4", With: map[string]any{"ref": "gh-pages"}}, use),
		"branch switch": wf(plain, wfStep{Run: "git checkout gh-pages"}, use),
	} {
		if p := checkoutProblems("w.yml", w); len(p) == 0 {
			t.Errorf("%s: checkoutProblems accepted it", name)
		}
	}
}
