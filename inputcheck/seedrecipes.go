package main

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/go-zpkg/packages/seedlist"
	"github.com/go-zpkg/zpkb/buildscript"
)

// Stable refusal codes. A code is a contract with the people reading a red
// dispatch: it is spelled in the message, documented in builder/README.md
// (inputcheck-codes table), and a test holds the two equal.
const (
	codeSeedRecipesBlank         = "SEED-RECIPES-BLANK"
	codeSeedRecipesIncomplete    = "SEED-RECIPES-INCOMPLETE"
	codeSeedRecipesUnconstrained = "SEED-RECIPES-UNCONSTRAINED"
	codeSeedRecipesUnread        = "SEED-RECIPES-UNREAD"
	codeSeedLockOverrides        = "SEED-LOCK-OVERRIDES-RECIPES"
	codePass2AmbientMissing      = "PASS2-AMBIENT-MISSING"
	codePass2Unpinned            = "PASS2-UNPINNED"
	codePass2PinsMissing         = "PASS2PINS-MISSING"
	codeLANNamespaceDenied       = "LAN-NAMESPACE-DENIED"
)

// refusalCodes is every code inputcheck can emit, with a one-line meaning.
var refusalCodes = map[string]string{
	codeSeedRecipesBlank:         "a seed dispatch names no recipes, which builds the nightly's unconstrained list",
	codeSeedRecipesIncomplete:    "a seed dispatch's recipes omit a member of the pass-1 list",
	codeSeedRecipesUnconstrained: "a seed dispatch names a project without the version constraint the toolchain puts on it",
	codeSeedRecipesUnread:        "the toolchain set could not be read at overlay_ref, or the toolchain's version constraints could not be read",
	codeSeedLockOverrides:        "a seed dispatch names a lock, which replaces recipes, so the list judged is not the list built",
	codePass2AmbientMissing:      "a pass-2 dispatch's recipes omit one of the factory's ambient projects",
	codePass2Unpinned:            "a pass 2 builds a project that has no exact pin in the lock (refused on the runner, before the chroot)",
	codePass2PinsMissing:         "the pass-2 pins gate binary (PASS2PINS) is unset or not executable, so the gate cannot run (refused on the runner, before the chroot)",
	codeLANNamespaceDenied:       "a LAN oci_to or seed_dist whose repository is not under the namespace the registry's ACL lets anonymous users create in",
}

// runnerCodes are the codes of refusalCodes that inputcheck never emits: they
// are decided on the runner, from a file inputcheck cannot read, by the script
// named here. Pass 2's lock is a path in the workspace, and what it pins is only
// known once the workspace is checked out, so the refusal is
// pass2pins/main.go's (run by builder/sovereign-build.sh), before the chroot or
// the unshare.
var runnerCodes = map[string]string{
	codePass2Unpinned:    "pass2pins/main.go",
	codePass2PinsMissing: "builder/sovereign-build.sh",
}

// checkSeedLock refuses lock with bootstrap=seed: the build step lets the lock
// override recipes, so SEED-RECIPES-INCOMPLETE would judge a list that is never
// built (or be skipped). A seed pass is built from its recipes list.
func checkSeedLock(lock string) error {
	if lock == "" {
		return nil
	}
	return refusal{codeSeedLockOverrides, "bootstrap=seed builds the recipes list and a lock overrides recipes, so the list that was judged would not be the one built; blank lock, and name the projects in recipes"}
}

// checkPass2Ambient refuses a pass-2 dispatch (a pass1-ledger entry) whose
// recipes omit an ambient project, before a runner is taken: zpkb would refuse
// it with FACTORY-AMBIENT-MISSING after the setup. A blank recipes input is the
// file's own list, and a lock is zpkb's to judge.
func checkPass2Ambient(recipes, lock string) error {
	if strings.TrimSpace(recipes) == "" || lock != "" {
		return nil
	}
	if missing := seedlist.Missing(recipes, buildscript.ZpkxAmbientProjects()); len(missing) > 0 {
		return refusal{codePass2AmbientMissing, fmt.Sprintf("a pass-2 dispatch is handed --require-ambient and zpkb refuses (FACTORY-AMBIENT-MISSING) a list that lacks the ambient projects; recipes omits %s", strings.Join(missing, " "))}
	}
	return nil
}

// refusal is an error that carries its stable code.
type refusal struct{ code, msg string }

func (r refusal) Error() string { return r.code + ": " + r.msg }

// readToolchainSet returns the package.hcl of the set go-zpkg/base-toolchain at
// the overlay ref. It is a variable so tests run offline.
var readToolchainSet = fetchToolchainSet

// maxSetBytes bounds what is read from the network: the real file is ~6 KB.
const maxSetBytes = 1 << 20

// rawBase is where the overlay is read from; a variable for the test server.
var rawBase = "https://raw.githubusercontent.com/go-zpkg/recipes/"

func fetchToolchainSet(ref string) ([]byte, error) {
	url := rawBase + ref + "/projects/" + seedlist.ToolchainSet + "/package.hcl"
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxSetBytes))
}

// checkSeedRecipes refuses a bootstrap=seed dispatch whose recipes omit a
// project of the pass-1 list (see package seedlist), or name one without the
// constraint the toolchain puts on it: pass 1g named gnu.org/gawk bare, built
// 5.4.2, and pass 2f found no gawk~5.3. A blank recipes input makes the build
// step chunk recipes.txt, the nightly's list: it names gawk bare, so it is
// refused too.
func checkSeedRecipes(recipes, ref string) error {
	if strings.TrimSpace(recipes) == "" {
		return refusal{codeSeedRecipesBlank, "bootstrap=seed with recipes blank builds recipes.txt, the nightly's list, which carries no version constraint; name the pass-1 list in recipes. `go run ./seedlist/cmd/seedlist --overlay <recipes checkout at overlay_ref>` prints it"}
	}
	src, err := readToolchainSet(ref)
	if err != nil {
		return refusal{codeSeedRecipesUnread, fmt.Sprintf("the set %s was not read at overlay_ref %s, so the recipes list cannot be judged: %v", seedlist.ToolchainSet, ref, err)}
	}
	members, err := seedlist.Members(src, seedlist.ToolchainSet)
	if err != nil {
		return refusal{codeSeedRecipesUnread, fmt.Sprintf("at overlay_ref %s: %v", ref, err)}
	}
	if missing := seedlist.Missing(recipes, seedlist.Union(members)); len(missing) > 0 {
		return refusal{codeSeedRecipesIncomplete, fmt.Sprintf("a seed pass must name every member of %s, the factory's ambient projects and go.dev; recipes omits %s. `go run ./seedlist/cmd/seedlist --overlay <recipes checkout at overlay_ref>` prints the list", seedlist.ToolchainSet, strings.Join(missing, " "))}
	}
	cons, err := seedlist.ToolchainConstraints()
	if err != nil {
		return refusal{codeSeedRecipesUnread, fmt.Sprintf("the version constraints were not read, so the recipes list cannot be judged: %v", err)}
	}
	if wrong := seedlist.Violations(recipes, cons); len(wrong) > 0 {
		return refusal{codeSeedRecipesUnconstrained, fmt.Sprintf("the next pass would find no version its toolchain accepts; %s", strings.Join(wrong, "; "))}
	}
	return nil
}
