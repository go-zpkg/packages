package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
)

// ⛔⛔ A PIN THAT CANNOT INSTALL STOPS EVERY BUILD BEFORE ANY RECIPE RUNS.
//
// go-zpkg/packages#487 pinned `go install github.com/go-zpkg/zpkx@v0.39.0` in
// build.yml and sovereign.yml. Every zpkx tag up to v0.39.0 declares
// `module github.com/go-zpkg/zpkgx` (the repository was renamed, the module
// line was not), so Go refuses the install:
//
//	version constraints conflict: module declares its path as:
//	github.com/go-zpkg/zpkgx but was required as: github.com/go-zpkg/zpkx
//
// The smoke run died in "build zpkb, pkgx and pkgm (static)", before a single
// recipe. zpkbpin_test.go only judges zpkb's version against a floor; nothing
// asked the question this file asks, for every pinned `go install`: does the
// go.mod AT THAT VERSION declare the path we are installing from? Go verifies
// that path itself, so the only way to know before merging is to read it.
//
// `@main` is not judged here (it has no version to resolve and is by
// definition the module's current declaration); only `@vX.Y.Z` pins are.
//
// The network is the point: the question is about what the module proxy
// serves for a tag, which no file in this tree can answer. The test runs in
// the CI test job (hosted runner, network) and is skipped only by -short.

// Since wfaudit --fix (go-fleettools/fleettools#514) the pin is the `require`
// line of tools/<name>/go.mod, read through toolrefs_test.go, and the question
// is asked of EVERY reference, `@main`-frozen pseudo-versions included: the
// proxy serves a pseudo-version's go.mod like a tag's.

// installPinsExpected is the denominator, asserted so a respelling of these
// lines cannot turn the scan into one that reads nothing and passes.
// It counts every `go -C tools/<name> install|tool -n <pkg>` of every workflow:
// build 4, catalogue 1, ci 7, darwin 3, fromscratch 1, reproduce 3, sonames 2,
// sovereign 4, vulnscan 2, wasip1-c 3, windows-c 3, windows-rust 2, windows 2.
const installPinsExpected = 37

type installPin struct {
	file    string
	pkg     string // package path as written after `go install`
	version string
}

// scanInstallPins resolves every workflow reference under root through the
// tools/ side modules, returning the problems it could not resolve.
func scanInstallPins(root string) ([]installPin, []string, error) {
	all, problems, err := resolveAllRefs(root)
	if err != nil {
		return nil, nil, err
	}
	var pins []installPin
	for _, r := range all {
		pins = append(pins, installPin{file: r.file, pkg: r.pkg, version: r.version})
	}
	return pins, problems, nil
}

// modFetcher returns the go.mod of module@version, or ok=false when that
// module path has no such version (a 404/410 from the proxy).
type modFetcher func(modulePath, version string) (data []byte, ok bool, err error)

// checkInstallPin finds the module that provides pkg at version, trying the
// longest path prefix first, and returns an error when no prefix resolves or
// when the go.mod it serves declares a different path.
func checkInstallPin(fetch modFetcher, pin installPin) error {
	for p := pin.pkg; p != "." && p != "/" && strings.Contains(p, "/"); p = path.Dir(p) {
		data, ok, err := fetch(p, pin.version)
		if err != nil {
			return fmt.Errorf("resolving %s@%s: %w", p, pin.version, err)
		}
		if !ok {
			continue
		}
		declared := modfile.ModulePath(data)
		if declared != p {
			return fmt.Errorf("`go install %s@%s` cannot install: the go.mod at that version declares "+
				"`module %s` but it is required as %s (go: version constraints conflict) — pin a tag whose go.mod "+
				"declares the path, or release one", pin.pkg, pin.version, declared, p)
		}
		return nil
	}
	return fmt.Errorf("`go install %s@%s`: no module on the proxy provides that package at that version",
		pin.pkg, pin.version)
}

// proxyFetcher reads <base>/<escaped path>/@v/<version>.mod, retrying server
// errors: a flaky proxy must not redden a pull request as if a pin were wrong,
// but an unanswered question is an error, never a pass.
func proxyFetcher(base string) modFetcher {
	return func(modulePath, version string) ([]byte, bool, error) {
		esc, err := module.EscapePath(modulePath)
		if err != nil {
			return nil, false, err
		}
		escV, err := module.EscapeVersion(version)
		if err != nil {
			return nil, false, err
		}
		url := base + "/" + esc + "/@v/" + escV + ".mod"
		var last error
		for attempt := 0; attempt < 4; attempt++ {
			if attempt > 0 {
				time.Sleep(time.Duration(attempt) * 2 * time.Second)
			}
			resp, err := http.Get(url)
			if err != nil {
				last = err
				continue
			}
			body, rerr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			resp.Body.Close()
			switch {
			case resp.StatusCode == http.StatusOK && rerr == nil:
				return body, true, nil
			case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
				return nil, false, nil
			default:
				last = fmt.Errorf("GET %s: HTTP %d (read: %v)", url, resp.StatusCode, rerr)
			}
		}
		return nil, false, last
	}
}

func TestEveryPinnedInstallDeclaresTheModulePathItIsInstalledFrom(t *testing.T) {
	if testing.Short() {
		t.Skip("reads the module proxy")
	}
	pins, problems, err := scanInstallPins(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range problems {
		t.Error(p)
	}
	if len(pins)+len(problems) != installPinsExpected {
		t.Errorf("found %d pinned `go install` line(s), expected %d — if a lane was added, removed or respelt, "+
			"move installPinsExpected deliberately", len(pins), installPinsExpected)
	}
	fetch := proxyFetcher("https://proxy.golang.org")
	seen := map[string]error{}
	for _, pin := range pins {
		key := pin.pkg + "@" + pin.version
		if _, done := seen[key]; !done {
			seen[key] = checkInstallPin(fetch, pin)
		}
		if err := seen[key]; err != nil {
			t.Errorf("%s: %v", pin.file, err)
		}
	}
}

// The offline half: the logic of the gate, against a proxy that serves the
// exact shape of the failure.
func TestInstallPinCheckAgainstAFakeProxy(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/github.com/go-zpkg/zpkx/@v/v0.39.0.mod":
			fmt.Fprint(w, "module github.com/go-zpkg/zpkgx\n\ngo 1.25\n")
		case "/github.com/go-zpkg/zpkx/@v/v0.40.0.mod":
			fmt.Fprint(w, "module github.com/go-zpkg/zpkx\n\ngo 1.25\n")
		case "/github.com/go-zpkg/zpkb/@v/v0.100.0.mod":
			fmt.Fprint(w, "module github.com/go-zpkg/zpkb\n")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	fetch := proxyFetcher(srv.URL)

	cases := []struct {
		pkg, ver string
		wantErr  string // substring; "" = pass
	}{
		{"github.com/go-zpkg/zpkx", "v0.39.0", "declares `module github.com/go-zpkg/zpkgx`"},
		{"github.com/go-zpkg/zpkx", "v0.40.0", ""},
		{"github.com/go-zpkg/zpkb/cmd/zpkb", "v0.100.0", ""},
		{"github.com/go-zpkg/zpkx", "v9.9.9", "no module on the proxy"},
	}
	for _, c := range cases {
		err := checkInstallPin(fetch, installPin{file: "x.yml", pkg: c.pkg, version: c.ver})
		switch {
		case c.wantErr == "" && err != nil:
			t.Errorf("%s@%s: unexpected error %v", c.pkg, c.ver, err)
		case c.wantErr != "" && (err == nil || !strings.Contains(err.Error(), c.wantErr)):
			t.Errorf("%s@%s: error %v, want one containing %q", c.pkg, c.ver, err, c.wantErr)
		}
	}
}

// Mutation proof in the new shape: the violation of #487 (a pin whose go.mod at
// that version declares another path), written as a side module's `require`,
// is found from a workflow line through the whole chain.
func TestInstallPinGateFindsTheOldViolationInTheNewShape(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "tools", "zpkx", "go.mod"),
		"module x/zpkx\n\ngo 1.27\n\ntool github.com/go-zpkg/zpkx\n\nrequire github.com/go-zpkg/zpkx v0.39.0 // indirect\n")
	writeFile(t, filepath.Join(root, ".github", "workflows", "w.yml"),
		"on:\n  push: {}\njobs:\n  j:\n    steps:\n      - name: install\n        run: |\n          go -C \"${{ github.workspace }}/tools/zpkx\" install github.com/go-zpkg/zpkx\n")
	pins, problems, err := scanInstallPins(root)
	if err != nil || len(problems) != 0 || len(pins) != 1 {
		t.Fatalf("scan: %v %v %v", pins, problems, err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/github.com/go-zpkg/zpkx/@v/v0.39.0.mod" {
			fmt.Fprint(w, "module github.com/go-zpkg/zpkgx\n")
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	err = checkInstallPin(proxyFetcher(srv.URL), pins[0])
	if err == nil || !strings.Contains(err.Error(), "declares `module github.com/go-zpkg/zpkgx`") {
		t.Errorf("the v0.39.0 violation went unnoticed: %v", err)
	}
	// And a workflow line naming a directory that does not exist is a problem,
	// not a silently smaller denominator.
	writeFile(t, filepath.Join(root, ".github", "workflows", "w2.yml"),
		"on:\n  push: {}\njobs:\n  j:\n    steps:\n      - name: install\n        run: go -C \"${{ github.workspace }}/tools/absent\" install example.com/x\n")
	_, problems, _ = scanInstallPins(root)
	if len(problems) != 1 {
		t.Errorf("a reference to a missing tools/ directory raised %d problems, want 1", len(problems))
	}
}
