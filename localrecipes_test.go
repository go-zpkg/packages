package main

import (
	"path/filepath"
	"regexp"
	"testing"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/semver"
)

// localRecipesArtifact is the first go-zpkg/artifact release that reads
// ZPKG_RECIPES and ZPKG_RECIPES_OVERLAY as an absolute local directory
// (go-zpkg/artifact#266).
const localRecipesArtifact = "v0.105.0"

// sovereign-build.sh points ZPKG_RECIPES and ZPKG_RECIPES_OVERLAY at the trees
// mounted in the chroot, and zpkx hands its environment to `zpkb factory`. So
// BOTH binaries the build workflow installs must link an artifact that reads a
// path as a path: an older one turns `/pantry/projects` into a scheme-less URL,
// every build tool's install check fails, and the factory drops the build
// dependencies (review of go-zpkg/packages#568).
//
// Every workflow that runs the sovereign build is held to it, not only
// build.yml: sovereign.yml installs the same two tools.
func TestTheToolsTheBuildInstallsReadLocalRecipeDirectories(t *testing.T) {
	re := regexp.MustCompile(`tools/(zpk[bx]-v[0-9][0-9.]*)"`)
	seen := map[string]bool{}
	for _, wfPath := range []string{".github/workflows/build.yml", ".github/workflows/sovereign.yml"} {
		local := map[string]bool{}
		for _, m := range re.FindAllStringSubmatch(readText(t, wfPath), -1) {
			local[m[1]] = true
			seen[m[1]] = true
		}
		for _, want := range []string{"zpkb", "zpkx"} {
			found := false
			for dir := range local {
				if regexp.MustCompile(`^` + want + `-v`).MatchString(dir) {
					found = true
				}
			}
			if !found {
				t.Fatalf("%s installs no %s from a tools/%s-v* side module", wfPath, want, want)
			}
		}
	}
	for dir := range seen {
		path := filepath.Join("tools", dir, "go.mod")
		f, err := modfile.Parse(path, []byte(readText(t, path)), nil)
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		for _, r := range f.Require {
			if r.Mod.Path == "github.com/go-zpkg/artifact" {
				got = r.Mod.Version
			}
		}
		if got == "" {
			t.Errorf("%s does not pin github.com/go-zpkg/artifact", path)
			continue
		}
		if semver.Compare(got, localRecipesArtifact) < 0 {
			t.Errorf("%s links go-zpkg/artifact %s, older than %s: it reads /pantry/projects as a URL", path, got, localRecipesArtifact)
		}
	}
}
