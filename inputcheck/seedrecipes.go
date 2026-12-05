package main

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/go-zpkg/packages/seedlist"
)

// Stable refusal codes. A code is a contract with the people reading a red
// dispatch: it is spelled in the message, documented in builder/README.md
// (inputcheck-codes table), and a test holds the two equal.
const (
	codeSeedRecipesIncomplete = "SEED-RECIPES-INCOMPLETE"
	codeSeedRecipesUnread     = "SEED-RECIPES-UNREAD"
)

// refusalCodes is every code inputcheck can emit, with a one-line meaning.
var refusalCodes = map[string]string{
	codeSeedRecipesIncomplete: "a seed dispatch's recipes omit a member of the pass-1 list",
	codeSeedRecipesUnread:     "the toolchain set could not be read at overlay_ref",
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
// project of the pass-1 list (see package seedlist). A blank recipes input is
// the file's own list and is not judged here.
func checkSeedRecipes(recipes, ref string) error {
	if strings.TrimSpace(recipes) == "" {
		return nil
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
	return nil
}
