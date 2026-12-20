package main

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/go-zpkg/packages/builder"
)

// pass1g is the recipes input of seed pass 1g with the constraints it lacked.
var pass1g = strings.NewReplacer(
	" gnu.org/gawk ", " gnu.org/gawk@~5.3 ",
	" kernel.org/linux-headers ", " kernel.org/linux-headers@~7.2 ",
).Replace(pass1gBare)

// pass1gBare is the recipes input of seed pass 1g as dispatched (run
// 50250599332): the 25 members of go-zpkg/base-toolchain, libcxx.llvm.org and
// go.dev, none constrained. It built gawk 5.4.2, which pass 2f refused.
const pass1gBare = "curl.se freedesktop.org/pkg-config gnu.org/autoconf gnu.org/automake gnu.org/bash gnu.org/binutils gnu.org/bison gnu.org/coreutils gnu.org/diffutils gnu.org/findutils gnu.org/gawk gnu.org/gcc/libstdcxx gnu.org/glibc gnu.org/grep gnu.org/gzip gnu.org/help2man gnu.org/libtool gnu.org/m4 gnu.org/make gnu.org/patch gnu.org/sed gnu.org/tar gnu.org/texinfo kernel.org/linux-headers llvm.org libcxx.llvm.org go.dev"

// withSet replaces the network read of the set with the committed fixture, and
// records the ref it was asked for.
func withSet(t *testing.T, fn func(ref string) ([]byte, error)) {
	t.Helper()
	old := readToolchainSet
	readToolchainSet = fn
	t.Cleanup(func() { readToolchainSet = old })
}

func fixtureSet(t *testing.T) func(string) ([]byte, error) {
	t.Helper()
	src, err := os.ReadFile("../seedlist/testdata/base-toolchain.hcl")
	if err != nil {
		t.Fatal(err)
	}
	return func(string) ([]byte, error) { return src, nil }
}

func codeOf(err error) string {
	var r refusal
	if errors.As(err, &r) {
		return r.code
	}
	return ""
}

func TestSeedPass1gRecipesPass(t *testing.T) {
	withSet(t, fixtureSet(t))
	in := seedIn()
	in.Recipes = pass1g
	in.OverlayRef = "ff7a8b2966e980894993dcefb54572ad77da2946"
	if _, err := Validate(in); err != nil {
		t.Fatal(err)
	}
}

// The list pass 1g was dispatched with: complete, and refused for the two
// constraints it drops.
func TestSeedPass1gAsDispatchedIsRefused(t *testing.T) {
	withSet(t, fixtureSet(t))
	in := seedIn()
	in.Recipes = pass1gBare
	_, err := Validate(in)
	if codeOf(err) != codeSeedRecipesUnconstrained {
		t.Fatalf("err = %v, want %s", err, codeSeedRecipesUnconstrained)
	}
	for _, want := range []string{"write gnu.org/gawk@~5.3", "write kernel.org/linux-headers@~7.2", "zpkb's base toolchain asks", "builder/toolchain.txt asks"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the message lacks %q: %v", want, err)
		}
	}
}

// With no readable constraints, a good list is refused rather than waved through.
func TestSeedRecipesWithoutReadableConstraintsIsRefused(t *testing.T) {
	withSet(t, fixtureSet(t))
	old := builder.Toolchain
	t.Cleanup(func() { builder.Toolchain = old })
	builder.Toolchain = "# nothing\n"
	in := seedIn()
	in.Recipes = pass1g
	if _, err := Validate(in); codeOf(err) != codeSeedRecipesUnread || !strings.Contains(err.Error(), "builder/toolchain.txt names no package") {
		t.Fatalf("err = %v, want the unreadable list named", err)
	}
}

func TestSeedRecipesConstraintSpellings(t *testing.T) {
	withSet(t, fixtureSet(t))
	for gawk, ok := range map[string]bool{
		"gnu.org/gawk@~5.3":              true,
		"gnu.org/gawk@=5.3.2":            true,
		"gnu.org/gawk":                   false,
		"gnu.org/gawk@^5.3":              false,
		"gnu.org/gawk@~5.3 gnu.org/gawk": false,
	} {
		in := seedIn()
		in.Recipes = strings.Replace(pass1g, "gnu.org/gawk@~5.3", gawk, 1)
		want := codeSeedRecipesUnconstrained
		if ok {
			want = ""
		}
		if _, err := Validate(in); codeOf(err) != want || (err == nil) != ok {
			t.Errorf("%s: err = %v, want code %q", gawk, err, want)
		}
	}
}

func TestSeedPass1zWithoutLibcxxIsRefused(t *testing.T) {
	withSet(t, fixtureSet(t))
	in := seedIn()
	in.Recipes = strings.Replace(pass1g, " libcxx.llvm.org", "", 1)
	_, err := Validate(in)
	if codeOf(err) != codeSeedRecipesIncomplete {
		t.Fatalf("err = %v, want %s", err, codeSeedRecipesIncomplete)
	}
	if !strings.Contains(err.Error(), "recipes omits libcxx.llvm.org. ") {
		t.Errorf("the message must name libcxx.llvm.org and only it: %v", err)
	}
}

func TestSeedRecipesNamesEveryOmittedProject(t *testing.T) {
	withSet(t, fixtureSet(t))
	in := seedIn()
	in.Recipes = "gnu.org/make"
	_, err := Validate(in)
	if codeOf(err) != codeSeedRecipesIncomplete {
		t.Fatalf("err = %v", err)
	}
	for _, p := range []string{"go.dev", "libcxx.llvm.org", "gnu.org/glibc", "llvm.org"} {
		if !strings.Contains(err.Error(), p) {
			t.Errorf("the message omits %s: %v", p, err)
		}
	}
}

func TestSeedRecipesReadsTheSetAtTheOverlayRef(t *testing.T) {
	var got string
	fix := fixtureSet(t)
	withSet(t, func(ref string) ([]byte, error) { got = ref; return fix(ref) })
	in := seedIn()
	in.Recipes = pass1g
	in.OverlayRef = "abc123"
	if _, err := Validate(in); err != nil {
		t.Fatal(err)
	}
	if got != "abc123" {
		t.Errorf("read at %q", got)
	}
	in.OverlayRef = ""
	if _, err := Validate(in); err != nil {
		t.Fatal(err)
	}
	if got != "main" {
		t.Errorf("a blank overlay_ref reads %q, want main", got)
	}
}

func TestFetchToolchainSetReadsTheOverlayAtTheRef(t *testing.T) {
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		if strings.Contains(r.URL.Path, "/gone/") {
			http.NotFound(w, r)
			return
		}
		io.WriteString(w, "members = {}\n")
	}))
	old := rawBase
	rawBase = srv.URL + "/"
	t.Cleanup(func() { rawBase = old })
	got, err := fetchToolchainSet("abc")
	if err != nil || string(got) != "members = {}\n" {
		t.Fatalf("got %q, %v", got, err)
	}
	if path != "/abc/projects/go-zpkg/base-toolchain/package.hcl" {
		t.Errorf("requested %s", path)
	}
	if _, err := fetchToolchainSet("gone"); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("a 404 must be an error naming the status, got %v", err)
	}
	srv.Close()
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Errorf("a dead server must be returned as an error, not crash: %v", r)
			}
		}()
		if _, err := fetchToolchainSet("abc"); err == nil {
			t.Error("a dead server must be an error")
		}
	}()
}

func TestSeedRecipesUnreadMessageNamesTheCause(t *testing.T) {
	withSet(t, func(string) ([]byte, error) { return nil, errors.New("HTTP 503 from the mirror") })
	in := seedIn()
	in.Recipes = pass1g
	_, err := Validate(in)
	if codeOf(err) != codeSeedRecipesUnread || !strings.Contains(err.Error(), "HTTP 503 from the mirror") {
		t.Fatalf("err = %v", err)
	}
}

func TestSeedRecipesIsRefusedWhenTheSetCannotBeRead(t *testing.T) {
	for name, fn := range map[string]func(string) ([]byte, error){
		"network": func(string) ([]byte, error) { return nil, errors.New("404") },
		"garbage": func(string) ([]byte, error) { return []byte("members = {{{"), nil },
		"empty":   func(string) ([]byte, error) { return []byte("members = {}\n"), nil },
	} {
		withSet(t, fn)
		in := seedIn()
		in.Recipes = pass1g
		if _, err := Validate(in); codeOf(err) != codeSeedRecipesUnread {
			t.Errorf("%s: err = %v, want %s", name, err, codeSeedRecipesUnread)
		}
	}
}

// A seed pass that names no recipes would build recipes.txt, where gawk has no
// constraint: refused, and without reaching the network.
func TestSeedWithBlankRecipesIsRefused(t *testing.T) {
	withSet(t, func(string) ([]byte, error) { t.Fatal("the set was read"); return nil, nil })
	for _, blank := range []string{"", "  "} {
		in := seedIn()
		in.Recipes = blank
		_, err := Validate(in)
		if codeOf(err) != codeSeedRecipesBlank || !strings.Contains(err.Error(), "recipes.txt") {
			t.Errorf("recipes %q: err = %v, want %s naming recipes.txt", blank, err, codeSeedRecipesBlank)
		}
	}
}

// A run that is not a seed pass is never judged, with or without a list, and
// does not reach the network.
func TestSeedRecipesOnlyJudgesASeedPass(t *testing.T) {
	withSet(t, func(string) ([]byte, error) { t.Fatal("the set was read"); return nil, nil })
	for _, recipes := range []string{"", "lz4.org"} {
		in := okTo(lanDest)
		in.Recipes = recipes
		if _, err := Validate(in); err != nil {
			t.Errorf("recipes %q: %v", recipes, err)
		}
	}
}

// The codes inputcheck can emit and the codes builder/README.md documents are
// one set, and every code is reached by a dispatch.
func TestEmittedRefusalCodesEqualDocumentedCodes(t *testing.T) {
	doc, err := os.ReadFile("../builder/README.md")
	if err != nil {
		t.Fatal(err)
	}
	text := string(doc)
	_, rest, ok := strings.Cut(text, "<!-- inputcheck-codes -->")
	if !ok {
		t.Fatal("builder/README.md has no inputcheck-codes table")
	}
	table, _, ok := strings.Cut(rest, "<!-- /inputcheck-codes -->")
	if !ok {
		t.Fatal("the inputcheck-codes table is not closed")
	}
	documented := map[string]bool{}
	for _, m := range regexp.MustCompile("(?m)^\\| `([A-Z][A-Z0-9-]+)` \\|").FindAllStringSubmatch(table, -1) {
		documented[m[1]] = true
	}
	if a, b := keys(refusalCodes), keys(documented); strings.Join(a, " ") != strings.Join(b, " ") {
		t.Fatalf("emitted %v, documented %v", a, b)
	}

	withSet(t, fixtureSet(t))
	incomplete := seedIn()
	incomplete.Recipes = "gnu.org/make"
	reached := map[string]bool{}
	_, err = Validate(incomplete)
	reached[codeOf(err)] = true
	bare := seedIn()
	bare.Recipes = pass1gBare
	_, err = Validate(bare)
	reached[codeOf(err)] = true
	withSet(t, func(string) ([]byte, error) { return nil, errors.New("down") })
	unread := seedIn()
	unread.Recipes = pass1g
	_, err = Validate(unread)
	reached[codeOf(err)] = true
	blank := seedIn()
	blank.Recipes = ""
	_, err = Validate(blank)
	reached[codeOf(err)] = true
	_, err = Validate(seedLockIn())
	reached[codeOf(err)] = true
	_, err = Validate(pass2In("gnu.org/make"))
	reached[codeOf(err)] = true
	_, err = Validate(okTo("oci://http://157.136.251.172:5111/seed/pass1"))
	reached[codeOf(err)] = true
	for c, script := range runnerCodes {
		// Decided on the runner: the script must spell the code it is named for.
		src, err := os.ReadFile("../" + script)
		if err != nil || !strings.Contains(string(src), c) {
			t.Errorf("%s is a runner code of %s, which does not spell it (%v)", c, script, err)
		}
		reached[c] = true
	}
	for c := range refusalCodes {
		if !reached[c] {
			t.Errorf("no dispatch in this test reaches %s", c)
		}
	}
	for c := range reached {
		if _, ok := refusalCodes[c]; !ok {
			t.Errorf("a refusal carries the undeclared code %q", c)
		}
	}
}

func seedLockIn() Inputs {
	in := seedIn()
	in.Lock = "locks/seed.lock.hcl"
	return in
}

func pass2In(recipes string) Inputs {
	in := okTo(lanDest)
	in.DistFrom = lanDest
	in.ExtraKeys = "lan-1-1:RWQf6LRCGA9i53mlYecO4IzT51TGPpvWucNSCh1CBM0QTaLn73Y7GFO3"
	in.Pass1Ledger = testLedger
	in.Recipes = recipes
	return in
}

// lock overrides recipes at build time, so a seed dispatch that names one would
// have its list judged and a different one built.
func TestSeedWithALockIsRefused(t *testing.T) {
	withSet(t, func(string) ([]byte, error) { t.Fatal("the set was read"); return nil, nil })
	_, err := Validate(seedLockIn())
	if codeOf(err) != codeSeedLockOverrides {
		t.Fatalf("err = %v, want %s", err, codeSeedLockOverrides)
	}
	withSet(t, fixtureSet(t))
	in := seedLockIn()
	in.Lock = ""
	if _, err := Validate(in); err != nil {
		t.Errorf("a blank lock is no lock: %v", err)
	}
}

// The pass-2 canary: one consumer recipe plus the four ambient projects passes,
// and a list without them is refused before any runner is taken.
func TestPass2CanaryNeedsTheAmbientProjects(t *testing.T) {
	canary := "lz4.org gnu.org/glibc kernel.org/linux-headers gnu.org/binutils libcxx.llvm.org"
	if _, err := Validate(pass2In(canary)); err != nil {
		t.Fatalf("canary refused: %v", err)
	}
	_, err := Validate(pass2In("lz4.org"))
	if codeOf(err) != codePass2AmbientMissing {
		t.Fatalf("err = %v, want %s", err, codePass2AmbientMissing)
	}
	for _, p := range []string{"gnu.org/glibc", "kernel.org/linux-headers", "gnu.org/binutils", "libcxx.llvm.org"} {
		if !strings.Contains(err.Error(), p) {
			t.Errorf("the message omits %s: %v", p, err)
		}
	}
	for name, in := range map[string]Inputs{"blank recipes": pass2In(""), "a lock": pass2In("lz4.org")} {
		if name == "a lock" {
			in.Lock = "locks/seed.lock.hcl"
		}
		if _, err := Validate(in); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// zpkb's ambient gate skips a test-only run and a mirror; so does inputcheck.
func TestPass2AmbientGateSkipsTestOnlyAndMirror(t *testing.T) {
	in := pass2In("lz4.org")
	in.Flags["test_only"] = "1"
	if _, err := Validate(in); err != nil {
		t.Errorf("test_only: %v", err)
	}
	in = pass2In("lz4.org")
	in.MirrorFrom = "oci://ghcr.io/go-zpkg/packages"
	in.RequireOrigin = "1"
	if _, err := Validate(in); codeOf(err) == codePass2AmbientMissing {
		t.Errorf("mirror_from: %v", err)
	}
}

func keys[V any](m map[string]V) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
