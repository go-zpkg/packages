// Command inputcheck validates the dispatch inputs of build.yml and
// sovereign.yml, and writes the validated spelling to $GITHUB_ENV.
//
// Inputs arrive as environment (IN_OCI_TO, IN_SEED_DIST, ...), never
// interpolated into a script. Every value is checked against a whitelist BEFORE
// anything is written to $GITHUB_ENV, because a line written there becomes an
// environment variable of every later step: a value holding a newline would
// write a second variable of the sender's choosing. Newlines and every other
// control character are refused explicitly, whatever the field.
//
// The rules live here, once, instead of as shell `case` blocks copied into two
// jobs of two workflows, so the setup job (which only decides) and the build
// job (which also writes) cannot disagree.
package main

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

var osExit = os.Exit

func main() { osExit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	cmd := RootCmd()
	cmd.SetArgs(args)
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)
	if err := cmd.Execute(); err != nil {
		return 1
	}
	return 0
}

// Inputs is every dispatch input the workflows hand to a shell or write to the
// environment. A field that was not dispatched is "".
type Inputs struct {
	OCITo        string
	DistFrom     string
	OverlayRef   string
	SeedDist     string
	MirrorFrom   string
	SourceMirror string
	Glibc        string
	Versions     string
	ExtraKeys    string
	SourceKeys   string
	// Pass1Ledger is the digest (sha256:<64 hex>) of the seed ledger the
	// pass-1 run recorded. A pass that consumes pass 1's output compares what
	// it installed against it.
	Pass1Ledger   string
	RequireOrigin string
	Lock          string
	Recipes       string
	MaxVersions   string
	Flags         map[string]string // blank-or-short switches: force, rebuild, ...
	HaveZpkgKey   bool
	// Verify is $ZPKG_VERIFY as the job inherited it; "0" is signature
	// verification off.
	Verify string
	// NoKeyCheck skips the "the production key must exist" refusal. The build
	// job runs on a self-hosted runner and holds NO secret, so it cannot know;
	// the preflight and publish jobs, which run on GitHub-hosted runners and do
	// hold it, make that check.
	NoKeyCheck bool
	// RunID is this run's id ($GITHUB_RUN_ID). An extra key is minted by an
	// EARLIER run, so its label must name a run that is not this one.
	RunID string
	// Platform is the job's platform (linux/x86-64, linux/aarch64), blank for a
	// job that is not one leg of the build matrix. A LAN destination must be the
	// registry of this platform's pool.
	Platform string
	// Matrix says the check runs where no single leg exists yet (the preflight
	// and the matrix generator): the platforms the dispatch will run on are then
	// the ones the `arch` input selects, every one of them judged. Arch is that
	// input; blank selects both pools. A set Platform wins over Matrix.
	Matrix bool
	Arch   string
	// Runner is the `runner` input: "github" moves every leg to a GitHub-hosted
	// runner, which reaches neither pool's LAN registry.
	Runner string
}

// archs is what the `arch` input may be: blank (every platform of the matrix)
// or exactly one architecture. The matrix generator matches the slug by suffix,
// so anything else (`64`) would select platforms this check never judged.
var archs = map[string]bool{"": true, "x86-64": true, "aarch64": true, "s390x": true}

func checkArch(in Inputs) error {
	if in.Matrix && !archs[in.Arch] {
		return fmt.Errorf("arch '%s' is not blank, x86-64, aarch64 or s390x", in.Arch)
	}
	return nil
}

// platformsOf lists the platforms whose registries the destination, dist_from
// and seed_dist must belong to: the one leg, or what the arch input selects.
func platformsOf(in Inputs) []string {
	switch {
	case in.Platform != "":
		return []string{in.Platform}
	case !in.Matrix:
		return nil
	case in.Arch == "":
		return []string{"linux/x86-64", "linux/aarch64"}
	}
	return []string{"linux/" + in.Arch}
}

const (
	defaultDist = "oci://ghcr.io/go-zpkg/packages"
)

// distList composes the ORDERED value a run reads dependencies from
// (ZPKG_DIST): the run's own staging registry first, when it has one (oci_to),
// then the registry the published artifacts are read from. A dependent of an
// artifact staged earlier in the same run can only resolve it if the staging
// registry is consulted, and the go-zpkg registry still answers for everything
// already published. Blank oci_to, or oci_to equal to dist_from, is one source.
func distList(ociTo, distFrom string) string {
	if ociTo == "" || ociTo == distFrom {
		return distFrom
	}
	return ociTo + " " + distFrom
}

var (
	registryRe = regexp.MustCompile(`^oci://[A-Za-z0-9./:_@-]+$`)
	seedRe     = regexp.MustCompile(`^oci://[A-Za-z0-9./:_@\[\]-]+$`)
	mirrorRe   = regexp.MustCompile(`^(https?|oci)://[A-Za-z0-9./:_@-]+$`)
	overlayRe  = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)
	glibcRe    = regexp.MustCompile(`^[0-9]+(\.[0-9]+){0,3}$`)
	versionsRe = regexp.MustCompile(`^[A-Za-z0-9.^~=<>*,_+ -]{1,128}$`)
	lockRe     = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)
	// A project, optionally constrained: `project@=version` (a pin), `@~` or
	// `@^` (a range), as seed/order.txt writes them. The operator is
	// load-bearing (a bare version is ambiguous), so `a@1` is refused. The
	// version uses the characters of versionsRe that make one word. pinpreflight
	// parses the same words; testdata/recipe-entries.txt is the table both read.
	recipeRe     = regexp.MustCompile(`^[A-Za-z0-9._/+-]+(@[=~^][A-Za-z0-9][A-Za-z0-9._+-]*)?$`)
	digitsRe     = regexp.MustCompile(`^[0-9]{1,6}$`)
	flagRe       = regexp.MustCompile(`^[A-Za-z0-9]{1,8}$`)
	keyNameRe    = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	keyMaterial  = regexp.MustCompile(`^RW[A-Za-z0-9+/]{54}$`)
	maxExtraKeys = 8
)

// noControl refuses a value holding a newline or any other control character.
func noControl(field, v string) error {
	for _, r := range v {
		switch {
		case r == '\n' || r == '\r':
			return fmt.Errorf("%s holds a newline", field)
		case r < 0x20 || r == 0x7f:
			return fmt.Errorf("%s holds a control character (%U)", field, r)
		}
	}
	return nil
}

func badChars(field, v, set string) error {
	return fmt.Errorf("%s '%s' is not %s", field, redact(v), set)
}

var schemeRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*://`)

// redact returns s with the userinfo of its authority replaced, so a refusal
// that echoes a destination never echoes a secret typed into it (`user:token@`
// before the host). Every message of this package that quotes a destination, a
// registry or an endpoint passes it through here; the log of a refused dispatch
// is public to whoever can read the run. Leading schemes are skipped (a doubled
// `oci://http://` too) and everything up to the last `@` is dropped, a `/` or a
// `:` inside the password included (the userinfo is not delimited by the first
// `/`: `user:pa/ss@host` is one userinfo). The only `@` that is not userinfo is
// the one of a digest reference (`repo@sha256:<hex>` at the end, after a `/`:
// a host with no path, `user:token@registry:5000`, has no digest), which is
// skipped. A string without userinfo is returned unchanged.
func redact(s string) string {
	head, rest := "", s
	for {
		loc := schemeRe.FindStringIndex(rest)
		if loc == nil {
			break
		}
		head += rest[:loc[1]]
		rest = rest[loc[1]:]
	}
	at := strings.LastIndexByte(rest, '@')
	for at >= 0 && strings.Contains(rest[:at], "/") && digestRe.MatchString(rest[at+1:]) {
		at = strings.LastIndexByte(rest[:at], '@')
	}
	if at < 0 {
		return s
	}
	return head + "REDACTED@" + rest[at+1:]
}

// digestRe is the tail of a digest reference, what follows the `@` of
// `repo@sha256:<hex>`: the OCI digest grammar (image-spec descriptor.md),
// algorithm components joined by [+._-], a colon, and at least 32 encoded
// characters, so that a port (`registry:5000`) is never taken for one.
var digestRe = regexp.MustCompile(`^[a-z][a-z0-9]*([+._-][a-z][a-z0-9]*)*:[a-zA-Z0-9=_-]{32,}$`)

// Result is what the build job exports to its later steps.
type Result struct {
	// Env is written to $GITHUB_ENV, in order.
	Env [][2]string
	// Effective is the registry a run publishes to: oci_to, else seed_dist
	// (which `zpkb factory --to "${OCI_TO:-$ZPKG_DIST}"` falls back to), else
	// the registry the run reads.
	Effective string
}

// Validate checks every field and returns what to export. workflow is "build"
// or "sovereign": the sovereign workflow has no seed_dist, mirror_from or
// source_mirror, and a blank oci_to means the default registry there.
func Validate(in Inputs) (Result, error) {
	var r Result
	fields := []struct{ name, v string }{
		{"oci_to", in.OCITo}, {"dist_from", in.DistFrom}, {"overlay_ref", in.OverlayRef},
		{"seed_dist", in.SeedDist}, {"mirror_from", in.MirrorFrom}, {"source_mirror", in.SourceMirror},
		{"glibc", in.Glibc}, {"versions", in.Versions}, {"extra_trusted_keys", in.ExtraKeys},
		{"source_trusted_keys", in.SourceKeys},
		{"require_origin", in.RequireOrigin}, {"lock", in.Lock}, {"recipes", in.Recipes},
		{"max_versions", in.MaxVersions},
	}
	for k, v := range in.Flags {
		fields = append(fields, struct{ name, v string }{k, v})
	}
	for _, f := range fields {
		if err := noControl(f.name, f.v); err != nil {
			return r, err
		}
	}
	for _, f := range []struct{ name, v string }{{"oci_to", in.OCITo}, {"dist_from", in.DistFrom}} {
		if f.v == "" {
			continue
		}
		if !strings.HasPrefix(f.v, "oci://") {
			return r, fmt.Errorf("'%s' is not an oci:// registry (%s)", redact(f.v), f.name)
		}
		if !registryRe.MatchString(f.v) {
			return r, badChars(f.name, f.v, "made of A-Za-z0-9./:_@-")
		}
		if !hasRepositoryPath(f.v) {
			return r, fmt.Errorf("'%s' names a registry host and no repository (%s); spell it oci://host/repo, for example oci://http://157.136.251.172:5111/seed-<name>/packages (a LAN push destination must be under seed-*, #554)", redact(f.v), f.name)
		}
	}
	// go-pkgx is closed in both directions: nothing is published there, and no
	// dependency is resolved from it.
	if looksGoPkgx(in.DistFrom) {
		return r, fmt.Errorf("dist_from %s: go-pkgx is refused; we no longer publish there and dependencies resolve from go-zpkg (%s) and the run's own staging registry only", redact(in.DistFrom), defaultDist)
	}
	if in.SeedDist != "" {
		if !strings.HasPrefix(in.SeedDist, "oci://") {
			return r, fmt.Errorf("'%s' is not an oci:// registry (seed_dist)", redact(in.SeedDist))
		}
		if !seedRe.MatchString(in.SeedDist) {
			return r, badChars("seed_dist", in.SeedDist, "made of A-Za-z0-9./:_@[]-")
		}
		if !hasRepositoryPath(in.SeedDist) {
			return r, fmt.Errorf("'%s' names a registry host and no repository (seed_dist); spell it oci://host/repo", redact(in.SeedDist))
		}
	}
	if in.SourceMirror != "" && !registryRe.MatchString(in.SourceMirror) {
		return r, badChars("source_mirror", in.SourceMirror, "an oci:// registry made of A-Za-z0-9./:_@-")
	}
	if in.MirrorFrom != "" && !mirrorRe.MatchString(in.MirrorFrom) {
		return r, badChars("mirror_from", in.MirrorFrom, "an http(s):// or oci:// dist made of A-Za-z0-9./:_@-")
	}
	ref := in.OverlayRef
	if ref == "" {
		ref = "main"
	}
	if strings.HasPrefix(ref, "-") || strings.Contains(ref, "..") || !overlayRe.MatchString(ref) {
		return r, fmt.Errorf("overlay_ref '%s' is not a branch, tag or SHA", ref)
	}
	if in.Glibc != "" && !glibcRe.MatchString(in.Glibc) {
		return r, badChars("glibc", in.Glibc, "a version such as 2.27.0")
	}
	if in.Versions != "" && (strings.HasPrefix(in.Versions, "-") || !versionsRe.MatchString(in.Versions)) {
		return r, badChars("versions", in.Versions, "a pkgx constraint (A-Za-z0-9.^~=<>*,_+ and spaces, not starting with -)")
	}
	if in.MaxVersions != "" && !digitsRe.MatchString(in.MaxVersions) {
		return r, badChars("max_versions", in.MaxVersions, "a number")
	}
	if in.Lock != "" {
		if !lockRe.MatchString(in.Lock) || strings.HasPrefix(in.Lock, "-") || strings.HasPrefix(in.Lock, "/") || strings.Contains(in.Lock, "..") {
			return r, badChars("lock", in.Lock, "a relative path inside this repository")
		}
	}
	for _, p := range strings.Fields(in.Recipes) {
		if !recipeRe.MatchString(p) || strings.HasPrefix(p, "-") {
			return r, badChars("recipes entry", p, "a project name (A-Za-z0-9._/+-), optionally constrained as project@=version, project@~version or project@^version")
		}
	}
	for k, v := range in.Flags {
		if v != "" && !flagRe.MatchString(v) {
			return r, badChars(k, v, "a short alphanumeric switch")
		}
	}
	switch in.RequireOrigin {
	case "", "1":
	default:
		return r, fmt.Errorf("require_origin must be blank or 1, not '%s'", in.RequireOrigin)
	}
	if in.RequireOrigin != "" && in.MirrorFrom == "" {
		return r, errors.New("require_origin reads the provenance of the artifact being copied, so it needs mirror_from")
	}
	if in.SeedDist != "" && (in.OCITo != "" || in.DistFrom != "") {
		return r, errors.New("seed_dist already names the one registry a seed run reads and writes; oci_to and dist_from cannot be combined with it")
	}
	if err := checkExtraKeys("extra_trusted_keys", in.ExtraKeys); err != nil {
		return r, err
	}
	// ⛔ TRUST FOR THE SOURCE ONLY. A promotion reads a seed signed with the seed
	// key, which clients must not trust, and extra_trusted_keys is refused for
	// go-zpkg because it would widen what the destination trusts. These keys
	// are read by the mirror step's verification of its SOURCE and by nothing
	// else: they are not handed to the publish job, an install or a test, and
	// so only a run that verifies a source has any use for them.
	if err := checkExtraKeys("source_trusted_keys", in.SourceKeys); err != nil {
		return r, err
	}
	if in.Pass1Ledger != "" && !ledgerDigestRe.MatchString(in.Pass1Ledger) {
		return r, errors.New("pass1_ledger_sha256 must be sha256: followed by 64 lowercase hex characters")
	}
	if in.Pass1Ledger != "" && in.ExtraKeys == "" {
		return r, errors.New("pass1_ledger_sha256 names the ledger of the pass whose output this run consumes, so it needs extra_trusted_keys")
	}
	if in.SourceKeys != "" && (in.MirrorFrom == "" || in.RequireOrigin == "") {
		return r, errors.New("source_trusted_keys is read only when a promotion verifies its source, so it needs mirror_from and require_origin=1")
	}

	distFrom := in.DistFrom
	if distFrom == "" {
		distFrom = defaultDist // a READ default only
	}
	// The destination a run publishes to is named, never inferred: oci_to, or
	// seed_dist (which names one registry for both). dist_from is only ever
	// read from, so it is not a fallback.
	switch {
	case in.OCITo != "":
		r.Effective = in.OCITo
	case in.SeedDist != "":
		r.Effective = in.SeedDist
	case testOnly(in):
		// Nothing is published.
	default:
		return r, errors.New("publishing requires an explicit destination; set oci_to (blank is refused, there is no default)")
	}
	if looksGoPkgx(r.Effective) {
		return r, fmt.Errorf("publishing requires an explicit destination; go-pkgx is refused as one, got %s", redact(r.Effective))
	}
	// The production key signs ONE destination, spelled exactly. A
	// destination that merely resembles it (another repository in the same
	// organisation, another case, a suffix) is refused rather than signed
	// with either key.
	prod := r.Effective == prodDest
	// One more go-zpkg destination exists, for exercising the hosted publish
	// job: smokeDest, spelled exactly. It is signed with the non-production
	// key (SIGN_PROD stays false) and is never a promotion target.
	smoke := r.Effective == smokeDest
	if looksGoZpkg(r.Effective) && !prod && !smoke {
		return r, fmt.Errorf("a destination naming go-zpkg must be exactly %s (or %s), got %s", prodDest, smokeDest, redact(r.Effective))
	}
	if smoke && (in.RequireOrigin != "" || in.MirrorFrom != "") {
		return r, fmt.Errorf("%s is never a promotion target: require_origin and mirror_from are refused for it", smokeDest)
	}
	// Every mirror is staged, and zpkb stages one only with its origin
	// authenticated: without require_origin nothing would vouch for the copy
	// between the build job and the job that signs it (go-zpkg/packages#500).
	if in.MirrorFrom != "" && in.RequireOrigin == "" {
		return r, errors.New("mirror_from stages a copy that the publish job signs, so it needs require_origin=1: the staged artifact must carry an authenticated origin")
	}
	// A seed run may turn signature verification off on its loopback registry,
	// and a mirror is only worth staging if verification is on.
	if in.MirrorFrom != "" && in.SeedDist != "" {
		return r, errors.New("mirror_from cannot be combined with seed_dist: a seed run may read its registry unverified, and a mirror must be verified")
	}
	seed := in.Flags["bootstrap"] == bootstrapSeed
	// ⛔ A pass that is seeded, or that consumes a seed pass's output (that is
	// what extra_trusted_keys is for: the ephemeral key that signed it), ALWAYS
	// verifies. Verification is about the signature, not the transport, so a
	// loopback or LAN http registry is no reason to turn it off.
	if in.Verify == "0" && (seed || in.ExtraKeys != "") {
		return r, errors.New("ZPKG_VERIFY=0 is refused on a seed pass and on a pass that consumes a seed pass's output (extra_trusted_keys): the signature is what vouches for it, whatever the transport")
	}
	if seed {
		if err := checkSeedPass(in, r.Effective); err != nil {
			return r, err
		}
		if err := checkSeedLock(in.Lock); err != nil {
			return r, err
		}
		if err := checkSeedRecipes(in.Recipes, ref); err != nil {
			return r, err
		}
	} else if in.Pass1Ledger != "" && !testOnly(in) && in.MirrorFrom == "" {
		// zpkb's ambient gate does not judge a test-only run or a mirror
		// (ambientgate.go), so neither is judged here.
		if err := checkPass2Ambient(in.Recipes, in.Lock); err != nil {
			return r, err
		}
	}
	if err := checkLANPlatforms(in); err != nil {
		return r, err
	}
	for _, f := range []struct{ name, v string }{{"oci_to", in.OCITo}, {"seed_dist", in.SeedDist}} {
		if err := checkLANNamespace(f.name, f.v); err != nil {
			return r, err
		}
	}
	if prod {
		if !in.HaveZpkgKey && !in.NoKeyCheck {
			return r, fmt.Errorf("publishing to %s needs secrets.ZPKG_SIGNING_KEY, which is empty. The old ARTIFACT_SIGNING_KEY never signs go-zpkg artifacts", redact(r.Effective))
		}
		if in.ExtraKeys != "" {
			return r, errors.New("extra_trusted_keys cannot be combined with a destination naming go-zpkg: a promotion into go-zpkg must not widen trust, it re-signs with ZPKG_SIGNING_KEY")
		}
	}
	// extra_trusted_keys widens what the run trusts, so it is for a LAN or
	// loopback registry only: the key it names is an ephemeral one that exists
	// for the pass-1 run and must not be accepted by a build that publishes
	// anywhere that is kept.
	if in.ExtraKeys != "" && PublishLane(r.Effective) != "lan" {
		return r, fmt.Errorf("extra_trusted_keys is accepted only with a LAN or loopback destination, got '%s': a key a dispatcher names must not widen trust for a build that publishes elsewhere", redact(r.Effective))
	}
	if err := checkPass1Labels(in.ExtraKeys, in.RunID); err != nil {
		return r, err
	}
	// A pass that trusts a pass-1 key reads ONLY pass-1's registry and runs
	// with no network but that registry (builder/sovereign-build.sh): what it
	// may reach is decided here, once, from the same list it resolves from.
	netAllow := ""
	if in.ExtraKeys != "" {
		var err error
		if netAllow, err = lanEndpoints(distList(in.OCITo, distFrom)); err != nil {
			return r, err
		}
		// A pass that trusts a key is a second pass: its seeded-origin gate and
		// its network namespace are tied to the pass-1 ledger digest and to the
		// sovereign rootfs build, so a key without either would be trusted with
		// both skipped.
		if in.Pass1Ledger == "" {
			return r, errors.New("extra_trusted_keys needs a pass1-ledger:sha256:<hex> entry: the digest of the ledger the pass-1 run recorded, without which the seeded-origin gate is skipped while the key is still trusted")
		}
		if v := in.Flags["sovereign"]; v == "0" || v == "false" {
			return r, errors.New("extra_trusted_keys needs a sovereign pass: sovereign=0 skips the seeded-origin gate and the network namespace while the key is still trusted")
		}
	}
	r.Env = [][2]string{
		// The only endpoints a pass-2 build can reach, `ip:port` separated by
		// commas; blank for every other run.
		{"NET_ALLOW", netAllow},
		{"OCI_TO", in.OCITo},
		// What the run publishes to, decided once, here: oci_to or seed_dist.
		// Blank only for test_only, which publishes nothing. Steps read THIS,
		// never a fallback of their own.
		{"PUBLISH_TO", r.Effective},
		{"DIST_FROM", distFrom},
		// The ORDERED ZPKG_DIST of a non-seed run: the run's staging registry
		// (oci_to) then distFrom. See distList.
		{"DIST_LIST", distList(in.OCITo, distFrom)},
		{"OVERLAY_URL", "https://raw.githubusercontent.com/go-zpkg/recipes/" + ref + "/projects"},
		{"SEED_DIST", in.SeedDist},
		// Validated public keys. Steps that install or verify hand them to
		// zpkb as ZPKG_EXTRA_TRUSTED_KEYS in their own env, so that the build
		// step is not given a trust variable the dispatch did not mean for it.
		{"EXTRA_KEYS", in.ExtraKeys},
		// Read by the mirror step alone, as `--source-trust`. publishOnly does
		// not carry it, and no step hands it to ZPKG_*: it is not trust for
		// anything a client or the post-publish test reads.
		{"SOURCE_KEYS", in.SourceKeys},
		// Read by the pass-2 verification alone, as `--seed-ledger-sha256`.
		{"PASS1_LEDGER_SHA256", in.Pass1Ledger},
		// Read by the SIGNING_KEY expressions: ZPKG_SIGNING_KEY signs only
		// when this is `true`, every other destination gets the other key.
		{"SIGN_PROD", strconv.FormatBool(prod)},
		// Signature verification may be off only for a throwaway registry on
		// loopback; see isLoopbackRegistry for what counts.
		{"SEED_LOOPBACK", strconv.FormatBool(in.SeedDist != "" && isLoopbackRegistry(in.SeedDist))},
		// Where the staged output is pushed from: see PublishLane.
		{"PUBLISH_LANE", PublishLane(r.Effective)},
		// The registry a SEED pass takes its build environment from: the one
		// constant above, never an input. Blank for every other run.
		{"SEED_FROM", seedFrom(seed)},
		// What `zpkb factory --bootstrap` is told: the host-tools bootstrap
		// only. `seed` is a different thing, and handing it to that flag would
		// build a seed pass from the runner's own tools.
		{"BOOTSTRAP_HOST", bootstrapHost(in.Flags["bootstrap"])},
		// Both seed passes hand `zpkb factory --require-ambient`: the factory
		// refuses (FACTORY-AMBIENT-MISSING) a recipe list that lacks glibc,
		// linux-headers, binutils or libcxx.llvm.org. Pass 1 is a seed pass;
		// pass 2 is the run that carries a pass1-ledger entry and gets no
		// --seed-ledger, so without this flag its gate would be inactive.
		{"REQUIRE_AMBIENT", requireAmbient(seed, in.Pass1Ledger)},
	}
	return r, nil
}

// bootstrapSeed is the value of the `bootstrap` input that asks for a SEED
// PASS: the toolchain's build environment is taken from go-pkgx, each package
// verified, and the outputs name that seed and are never promoted. The
// dispatch has 25 inputs, GitHub's ceiling, so this is a value of one that
// exists, and the source it reads is a constant rather than an input — a
// configurable seed registry is a configurable trust anchor.
const bootstrapSeed = "seed"

// requireAmbient is "1" for the two passes of a seed build — bootstrap=seed, or
// a run that carries a pass1-ledger entry — and blank for every other run.
func requireAmbient(seed bool, pass1Ledger string) string {
	if seed || pass1Ledger != "" {
		return "1"
	}
	return ""
}

// seedSource is the registry a seed pass reads its build environment from.
const seedSource = "oci://ghcr.io/go-pkgx/packages"

func seedFrom(seed bool) string {
	if seed {
		return seedSource
	}
	return ""
}

func bootstrapHost(v string) string {
	if v == bootstrapSeed {
		return ""
	}
	return v
}

// checkSeedPass is every refusal that belongs to bootstrap=seed.
//
// ⛔ A SEED PASS NEVER REACHES A HOSTED DESTINATION. Its artifacts were built in
// an environment somebody else's registry supplied; the build records that and
// promotion refuses it. Only a LAN destination is a place such an output may
// go, and it goes there signed with the run's own ephemeral key.
func checkSeedPass(in Inputs, effective string) error {
	if PublishLane(effective) != "lan" {
		return fmt.Errorf("bootstrap=seed publishes only to the LAN or a loopback registry, got '%s': a seed-built artifact is never published to a hosted registry, and a promotion is made from a rebuild of our own outputs", redact(effective))
	}
	switch {
	case in.MirrorFrom != "":
		return errors.New("bootstrap=seed builds and mirror_from copies: one run does not do both")
	case in.SeedDist != "":
		return errors.New("bootstrap=seed cannot be combined with seed_dist, which is a different way of reading a throwaway registry")
	// require_origin and source_trusted_keys need mirror_from, which the first
	// case already refuses: Validate rejects them earlier, so no case is kept
	// here that no input can reach.
	case in.ExtraKeys != "":
		return errors.New("bootstrap=seed is verified against the compiled-in keys only: extra_trusted_keys is refused, it names who else may vouch for what the pass installs")
	case testOnly(in):
		return errors.New("bootstrap=seed builds, test_only publishes nothing: pick one")
	}
	if v := in.Flags["sovereign"]; v == "0" || v == "false" {
		return errors.New("bootstrap=seed builds inside the rootfs staged from the seed: sovereign=0 would build with the runner's distribution instead")
	}
	if in.MaxVersions == "" {
		return errors.New("bootstrap=seed with max_versions blank means every version of every project. Pass max_versions=1, or state a number")
	}
	return nil
}

// hasRepositoryPath reports whether `oci://[http(s)://]host[:port]/repo` names
// a repository after the host. zpkb publish-stage refuses a destination that
// does not ("oci ref ... has no repository path"), and it does so per artifact
// after the whole build: a LAN dispatch with oci_to=oci://http://157.136.251.172:5111
// compiled for an hour and published 0 of 15 (go-zpkg/packages run
// 45415651745). The refusal belongs at the dispatch.
func hasRepositoryPath(dest string) bool {
	h := strings.TrimPrefix(dest, "oci://")
	h = strings.TrimPrefix(strings.TrimPrefix(h, "http://"), "https://")
	_, repo, found := strings.Cut(h, "/")
	return found && strings.Trim(repo, "/") != ""
}

// lanRegistries is the ONE table of the private registries on a pool's own
// network, by the architecture of the runners that reach it: amd64 runs on
// garm-ci (OpenStack), arm64 on the Incus host, and neither network is opened
// to the other (go-zpkg/packages#554). A GitHub-hosted runner cannot reach
// either, and neither asks for credentials. The cache probe, the publish lane
// and the second-pass endpoint list all read this table.
var lanRegistries = []struct{ arch, hostPort string }{
	{"x86-64", "157.136.251.172:5111"},
	{"aarch64", "10.46.81.1:5111"},
}

// lanWriteGlob is the ONE place that says which top-level namespace of a
// lanRegistries registry anonymous users may create in. It is the ACL of the
// garm-ci zot (157.136.251.172:5111, zot v2.1.23): anonymous `read` on
// go-zpkg/packages/**, anonymous `read, create` on seed-*/**, everything else
// denied, and `update` and `delete` never granted (go-zpkg/packages#554, comment
// 7374212121; tools/zotaclcheck probes it live; zot accessControl:
// https://zotregistry.dev). The Incus zot (10.46.81.1:5111) is NOT known to
// have this ACL: #554 comment 7374212121 item 3 says its ACL was never reviewed
// and comment 7392422458 records that it has NO accessControl at all (open,
// HIGH). This gate applies the garm-ci ACL to BOTH hosts as a deliberate common
// rule, the policy the Incus zot is to be brought to (#554), so a dispatch that
// would break on either is refused. A push anywhere else fails per package,
// after the whole build, with "basic credential not found". When the ACL
// changes, edit this constant and tools/zotaclcheck, nothing else. Because
// `update` is never granted, a re-run needs a fresh namespace.
const lanWriteGlob = "seed-*"

// lanNamespaceAllowed reports whether a canonical LAN destination's repository
// lies under lanWriteGlob/**. The glob is matched against the first path segment
// only (`*` does not cross a `/`), and the segment must have something after
// the literal prefix: zot matches repositories with doublestar, where
// `seed-*/**` does not match `seed-` (no empty suffix). path.Match would accept
// it, so the empty suffix is refused here. The error of path.Match is only for
// a malformed pattern, which the constant is not.
func lanNamespaceAllowed(dest string) bool {
	_, repo, _ := strings.Cut(strings.TrimPrefix(dest, "oci://http://"), "/")
	ns, _, _ := strings.Cut(repo, "/")
	ok, _ := path.Match(lanWriteGlob, ns)
	return ok && ns != strings.TrimSuffix(lanWriteGlob, "*")
}

// lanHostMatch reports whether dest, however it is spelled, names one of the
// lanRegistries hosts on the registry's own port: `oci://` then an optional
// http:// or https:// (any case), optional userinfo, the host (any case) and a
// port compared as a number (`05111` is 5111). bad is non-empty when dest names
// a LAN host but cannot be judged (userinfo, a missing or non-numeric port): a
// destination that looks like a LAN host and cannot be parsed is refused, never
// passed. bad never echoes dest, which may carry a secret.
//
// The host is canonicalised before the comparison: a trailing dot is dropped
// (`host.:5111` is the same machine), a bracketed `[::ffff:a.b.c.d]` is read as
// the IPv4 address it wraps, and an IPv4 octet written with a leading zero is
// refused when either reading, decimal or octal (inet_aton), is a LAN host,
// because the dispatcher and the registry client may not agree on which. The
// host is also read the way inet_aton(3) reads it (glibc; each part by its own
// prefix: `0x` hex, a leading `0` octal, else decimal, and the short forms
// a.b.c, a.b and a, whose last part fills the remaining bytes): a spelling
// other than the canonical dotted decimal that reads as a LAN host is refused,
// not judged, so `0235.136.251.172`, `0x9d.136.251.172` and `157.136.64428` are
// refused while the same spellings of other hosts pass. `[::a.b.c.d]`, the
// IPv4-compatible form, is read like `[::ffff:a.b.c.d]`. A second scheme (`oci://http://http://host`) is refused: the client takes
// another host out of it. A DNS name that merely RESOLVES to a LAN address is
// out of scope here: judging it needs a resolver, and the answer may change
// between dispatch and push. The zot ACL is enforced server-side, so such a
// destination still fails for want of write access; this gate exists to say so
// at the dispatch rather than after the build.
func lanHostMatch(dest string) (matched bool, bad string) {
	rest, ok := strings.CutPrefix(dest, "oci://")
	if !ok {
		return false, ""
	}
	for _, s := range []string{"http://", "https://"} {
		if strings.HasPrefix(strings.ToLower(rest), s) {
			rest = rest[len(s):]
			break
		}
	}
	if schemeRe.MatchString(rest) {
		return true, "carries a second scheme (oci://http://http://...), which names another host to the registry client"
	}
	authority, _, _ := strings.Cut(rest, "/")
	userinfo := strings.Contains(authority, "@")
	authority = strings.ToLower(authority[strings.LastIndexByte(authority, '@')+1:])
	host, port, _ := strings.Cut(authority, ":")
	if strings.HasPrefix(authority, "[") {
		inner, tail, closed := strings.Cut(authority[1:], "]")
		addr, err := netip.ParseAddr(inner)
		if !closed || err != nil || (tail != "" && tail[0] != ':') {
			return true, "has a bracketed host that is not an IP address followed by an optional port"
		}
		addr = addr.Unmap()
		if a16 := addr.As16(); addr.Is6() && [12]byte(a16[:12]) == [12]byte{} {
			addr = netip.AddrFrom4([4]byte(a16[12:]))
		}
		host, port = addr.String(), strings.TrimPrefix(tail, ":")
	}
	host = strings.TrimRight(host, ".")
	if ambiguousLAN(host) {
		return true, "spells an IPv4 host other than in dotted decimal (a leading zero, hex, a short form), which reads differently by client"
	}
	for _, r := range lanRegistries {
		h, p, _ := strings.Cut(r.hostPort, ":")
		if host != h {
			continue
		}
		if userinfo {
			return true, "carries user@ credentials in the URL, which is refused for a LAN registry (secrets never go in a URL)"
		}
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil {
			return true, "names a LAN registry host with a port that is not a number"
		}
		if want, _ := strconv.ParseUint(p, 10, 16); n == want {
			return true, ""
		}
	}
	return false, ""
}

// ambiguousLAN reports whether h is a spelling, other than the canonical dotted
// decimal, of the host of a lanRegistries entry: its reading by inet_aton(3)
// (glibc; per part `0x` hex, a leading `0` octal, else decimal; a.b.c, a.b and
// a are accepted and the last part fills the remaining bytes), or its reading
// with the zeros of each part dropped (`0157` as 157). The canonical spelling
// is not ambiguous and is compared as it is; a spelling of a host outside the
// table is not judged.
func ambiguousLAN(h string) bool {
	pad := strings.Split(h, ".")
	for i, p := range pad {
		pad[i] = strings.TrimLeft(p, "0")
	}
	for _, c := range []string{inetAton(h), strings.Join(pad, ".")} {
		for _, r := range lanRegistries {
			if t, _, _ := strings.Cut(r.hostPort, ":"); c == t && c != h {
				return true
			}
		}
	}
	return false
}

// inetAton returns the dotted decimal that glibc's inet_aton(3) reads h as
// (https://github.com/bminor/glibc/blob/master/resolv/inet_addr.c), or
// "" when it reads none (more than four parts, a part that is not a number, a
// value that does not fit). "" is the host of no table entry.
func inetAton(h string) string {
	parts := strings.Split(h, ".")
	if len(parts) > 4 {
		return ""
	}
	var v uint64
	for i, p := range parts {
		base, digits := 10, p
		if d, ok := strings.CutPrefix(p, "0x"); ok {
			base, digits = 16, d
		} else if len(p) > 1 && p[0] == '0' {
			base, digits = 8, p[1:]
		}
		n, err := strconv.ParseUint(digits, base, 32)
		if err != nil {
			return ""
		}
		width := uint(8) // a part before the last is one byte; the last fills the rest
		if i == len(parts)-1 {
			width = 8 * uint(5-len(parts))
		}
		if n >= 1<<width {
			return ""
		}
		v = v<<width | n
	}
	a := uint32(v)
	return netip.AddrFrom4([4]byte{byte(a >> 24), byte(a >> 16), byte(a >> 8), byte(a)}).String()
}

// checkLANNamespace refuses a LAN destination that is written to (oci_to, and
// seed_dist, which a seed run reads AND publishes) when anonymous users cannot
// create in its namespace, or when it names a LAN registry in any spelling but
// the canonical oci://http://host:port/repo (another spelling would skip every
// LAN rule). Loopback and hosted destinations have no such ACL and are not
// judged; dist_from is read-only and is not judged either.
func checkLANNamespace(field, dest string) error {
	matched, bad := lanHostMatch(dest)
	if !matched {
		return nil
	}
	if bad != "" {
		return refusal{codeLANNamespaceDenied, fmt.Sprintf("%s %s", field, bad)}
	}
	if !isLANRegistry(dest) {
		return refusal{codeLANNamespaceDenied, fmt.Sprintf("%s '%s' names a LAN registry in a spelling the LAN rules do not recognise: write it exactly oci://http://host:port/seed-<name>/<repo>, lowercase, no user@, no trailing dot after the host, no leading zero in the port", field, redact(dest))}
	}
	if lanNamespaceAllowed(dest) {
		return nil
	}
	hostPort, repo, _ := strings.Cut(strings.TrimPrefix(dest, "oci://http://"), "/")
	example := "oci://http://" + hostPort + "/" + strings.TrimSuffix(lanWriteGlob, "*") + strings.ReplaceAll(strings.Trim(strings.TrimPrefix(repo, "seed/"), "/"), "/", "-")
	return refusal{codeLANNamespaceDenied, fmt.Sprintf("%s '%s' is on a LAN registry whose ACL lets anonymous users create only under '%s/**' (the garm-ci zot's ACL, applied to both LAN registries as a common rule): a push elsewhere fails per package, after the build, with 'basic credential not found' (go-zpkg/packages#554). The ACL never grants update, so use a fresh namespace per run, for example %s-YYYYMMDD", field, dest, lanWriteGlob, example)}
}

// LANRegistry returns the host:port of the registry reachable from runners of
// a platform ("linux/aarch64", or the bare architecture "aarch64").
func LANRegistry(platform string) (string, bool) {
	arch := platform[strings.LastIndexByte(platform, '/')+1:]
	for _, r := range lanRegistries {
		if r.arch == arch {
			return r.hostPort, true
		}
	}
	return "", false
}

// isLANRegistry reports whether dest is exactly one of the table's registries,
// or a repository under it. Exact, never a prefix of the host: `…5111x` and
// `…5111.evil` are other machines.
func isLANRegistry(dest string) bool {
	for _, r := range lanRegistries {
		base := "oci://http://" + r.hostPort
		if dest == base || strings.HasPrefix(dest, base+"/") {
			return true
		}
	}
	return false
}

// checkLANPlatform refuses a LAN destination whose registry is not the one
// reachable from the job's platform: neither pool's network is opened to the
// other (go-zpkg/packages#554), so an amd64 job given the arm64 registry (or
// the reverse) would build for an hour and publish nothing. A blank platform
// (a job that is not one leg of the matrix) and a platform with no registry of
// its own are not judged; loopback and hosted destinations are not LAN.
func checkLANPlatform(platform, field, dest string) error {
	if platform == "" || !isLANRegistry(dest) {
		return nil
	}
	want, ok := LANRegistry(platform)
	if !ok {
		return nil
	}
	base := "oci://http://" + want
	if dest == base || strings.HasPrefix(dest, base+"/") {
		return nil
	}
	return fmt.Errorf("%s '%s' is a LAN registry that a %s job cannot reach: its own is %s (amd64 and arm64 pools each reach only their own)", field, redact(dest), platform, want)
}

// checkLANPlatforms judges oci_to, dist_from and seed_dist against every
// platform the dispatch runs on. With the arch input blank the matrix runs both
// pools, so a LAN registry (one pool's own) is refused here, up front, rather
// than failing the other pool's leg an hour in (go-zpkg/packages#554).
func checkLANPlatforms(in Inputs) error {
	if err := checkArch(in); err != nil {
		return err
	}
	if in.Runner == "github" {
		for _, f := range []struct{ name, v string }{{"oci_to", in.OCITo}, {"dist_from", in.DistFrom}, {"seed_dist", in.SeedDist}} {
			if isLANRegistry(f.v) {
				return fmt.Errorf("%s '%s' is a LAN registry and runner=github puts every leg on a GitHub-hosted runner, which reaches neither pool's network", f.name, redact(f.v))
			}
		}
	}
	for _, p := range platformsOf(in) {
		for _, f := range []struct{ name, v string }{{"oci_to", in.OCITo}, {"dist_from", in.DistFrom}, {"seed_dist", in.SeedDist}} {
			if err := checkLANPlatform(p, f.name, f.v); err != nil {
				if in.Matrix && in.Arch == "" && in.Platform == "" {
					err = fmt.Errorf("%w; arch is blank, so the matrix runs every platform and one of them could never reach it: pass arch=<that platform's> or use a loopback or hosted registry", err)
				}
				return err
			}
		}
	}
	return nil
}

// PublishLane says which job pushes what a build staged:
//
//	"none"   nothing is published (test_only)
//	"lan"    the destination is on the pool's own machine or network (loopback,
//	         or the private smoke registry). The self-hosted build job pushes it,
//	         UNAUTHENTICATED and UNSIGNED, because it holds no credential and
//	         a hosted runner could not reach it.
//	"hosted" everything else. A fresh GitHub-hosted runner signs and pushes,
//	         holding the registry token and the signing key.
//
// The classification is exact, never a prefix or glob match of a host name.
func PublishLane(dest string) string {
	switch {
	case dest == "":
		return "none"
	case isLoopbackRegistry(dest), isLANRegistry(dest):
		return "lan"
	default:
		return "hosted"
	}
}

// isLoopbackRegistry reports whether an `oci://host[:port]/repo` names the
// local machine: the host is EXACTLY 127.0.0.1, [::1] or localhost, and what
// follows it is nothing or a numeric port. No glob, no prefix: `127.0.0.1@h`,
// `127.evil.example` and `localhost.example` are other machines.
func isLoopbackRegistry(dist string) bool {
	h, ok := strings.CutPrefix(dist, "oci://")
	if !ok {
		return false
	}
	h, _, _ = strings.Cut(h, "/")
	host, rest := h, ""
	if strings.HasPrefix(h, "[") {
		// No closing bracket leaves end at -1, an empty host, refused below.
		end := strings.IndexByte(h, ']')
		host, rest = h[:end+1], h[end+1:]
	} else if i := strings.IndexByte(h, ':'); i >= 0 {
		host, rest = h[:i], h[i:]
	}
	switch host {
	case "127.0.0.1", "[::1]", "localhost":
	default:
		return false
	}
	if rest == "" {
		return true
	}
	port, ok := strings.CutPrefix(rest, ":")
	if !ok || port == "" || len(port) > 5 {
		return false
	}
	for _, c := range port {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// prodDest is the one destination the production signing key may sign.
const prodDest = "oci://ghcr.io/go-zpkg/packages"

// smokeDest is the one non-production destination under go-zpkg, there so the
// hosted publish job can be exercised without touching production.
const smokeDest = "oci://ghcr.io/go-zpkg/smoke"

// looksGoZpkg is deliberately the broad match: a destination that merely
// contains the name must be exactly prodDest, or it is refused.
func looksGoZpkg(dest string) bool { return strings.Contains(strings.ToLower(dest), "go-zpkg") }

// looksGoPkgx is the broad match, like looksGoZpkg: nothing is published to
// the go-pkgx registry any more, whatever the spelling or case.
func looksGoPkgx(dest string) bool { return strings.Contains(strings.ToLower(dest), "go-pkgx") }

// testOnly reports a run that builds and tests without publishing.
func testOnly(in Inputs) bool {
	v := in.Flags["test_only"]
	return v != "" && v != "0" && v != "false"
}

// checkExtraKeys validates `name:RW<base64>` entries separated by whitespace
// (go-zpkg/artifact trust.go ParseSigners).
//
// field names the input in the refusal: extra_trusted_keys and
// source_trusted_keys are the same shape and two different trusts.
func checkExtraKeys(field, v string) error {
	for _, r := range v {
		if !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || strings.ContainsRune("._:+/ -", r)) {
			return fmt.Errorf("%s holds a character outside A-Za-z0-9._:+/ - and the space separator", field)
		}
	}
	entries := strings.Fields(v)
	if len(entries) > maxExtraKeys {
		return fmt.Errorf("%s names %d keys, more than %d", field, len(entries), maxExtraKeys)
	}
	for _, e := range entries {
		name, key, ok := strings.Cut(e, ":")
		if !ok {
			return fmt.Errorf("%s entry '%s' is not name:key", field, e)
		}
		if !keyNameRe.MatchString(name) {
			return fmt.Errorf("%s name '%s' is empty, longer than 64 or outside A-Za-z0-9._-", field, name)
		}
		if !keyMaterial.MatchString(key) {
			return fmt.Errorf("%s key for '%s' is not RW plus 54 base64 characters, 56 in all (a minisign public key)", field, name)
		}
	}
	return nil
}

// ledgerDigestRe is the canonical form of a seed-ledger digest.
var ledgerDigestRe = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// pass1Label is the only label an extra key may carry: `lan-<run id>-<attempt>`,
// the name seedkey is given by the run that minted the key (build.yml,
// LAN_KEY_NAME). The label is what ties a pasted key to the run that filled the
// registry it verifies, so a key with any other name is refused.
var pass1Label = regexp.MustCompile(`^lan-([0-9]{1,18})-([0-9]{1,6})$`)

// checkPass1Labels refuses an extra key whose label does not name an EARLIER
// run: the pass that mints a key cannot be the pass that trusts it. The label
// is a binding to a run, not a proof that the run exists or filled dist_from.
func checkPass1Labels(extraKeys, runID string) error {
	entries := strings.Fields(extraKeys)
	if len(entries) == 0 {
		return nil
	}
	if runID == "" || len(runID) > 18 || strings.Trim(runID, "0123456789") != "" {
		return errors.New("extra_trusted_keys needs this run's id to check the key's label against, and none was given")
	}
	cur, _ := strconv.ParseUint(runID, 10, 63)
	for _, e := range entries {
		name, _, _ := strings.Cut(e, ":")
		m := pass1Label.FindStringSubmatch(name)
		if m == nil {
			return fmt.Errorf("extra_trusted_keys label '%s' is not lan-<pass-1 run id>-<attempt>: a key is accepted only under the name of the run that minted it", name)
		}
		id, err := strconv.ParseUint(m[1], 10, 63)
		if err != nil || id == 0 || id >= cur {
			return fmt.Errorf("extra_trusted_keys label '%s' does not name an earlier run than this one (%s)", name, runID)
		}
	}
	return nil
}

// lanEndpoints turns a ZPKG_DIST list into the `ip:port` endpoints a second
// pass may reach. Every entry must be a LAN or loopback registry named by an
// IPv4 literal and an explicit port: a host name is a resolver answer the
// pass would have to be allowed to ask for, and a hosted registry is not what
// a pass that reads only pass-1's outputs reads from.
func lanEndpoints(list string) (string, error) {
	var out []string
	seen := map[string]bool{}
	for _, d := range strings.Fields(list) {
		if PublishLane(d) != "lan" {
			return "", fmt.Errorf("extra_trusted_keys names a second pass, which reads only the pass-1 LAN or loopback registry, got '%s'", redact(d))
		}
		h := strings.TrimPrefix(strings.TrimPrefix(d, "oci://"), "http://")
		h, _, _ = strings.Cut(h, "/")
		host, port, ok := strings.Cut(h, ":")
		ip := net.ParseIP(host)
		if !ok || ip == nil || ip.To4() == nil || !digitsRe.MatchString(port) || port == "0" {
			return "", fmt.Errorf("extra_trusted_keys names a second pass: '%s' must name its registry as an IPv4 address and a port, so the pass can be given that endpoint and no network", redact(d))
		}
		ep := host + ":" + port
		if !seen[ep] {
			seen[ep] = true
			out = append(out, ep)
		}
	}
	return strings.Join(out, ","), nil
}

// writeEnv appends validated pairs to the $GITHUB_ENV file. A value holding a
// newline is refused here too, so that no future caller can write a second
// variable by accident.
func writeEnv(path string, pairs [][2]string) error {
	var b strings.Builder
	for _, p := range pairs {
		if strings.ContainsAny(p[0]+p[1], "\n\r") || strings.Contains(p[0], "=") || p[0] == "" {
			return fmt.Errorf("refusing to write %q to the environment file", p[0])
		}
		b.WriteString(p[0] + "=" + p[1] + "\n")
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.WriteString(b.String())
	return errors.Join(werr, f.Close())
}

// publishOnly keeps the variables a publish job reads: where it pushes, which
// extra keys it trusts, which signing key applies and which lane it is on.
func publishOnly(env [][2]string) [][2]string {
	var out [][2]string
	for _, p := range env {
		switch p[0] {
		case "PUBLISH_TO", "EXTRA_KEYS", "SIGN_PROD", "PUBLISH_LANE":
			out = append(out, p)
		}
	}
	return out
}

// ledgerEntryPrefix introduces, inside extra_trusted_keys, the digest of the
// seed ledger the pass-1 run recorded. workflow_dispatch takes at most 25
// inputs and the workflow already has 25, so the digest travels in the one
// input a second pass already needs.
const ledgerEntryPrefix = "pass1-ledger:"

// splitLedgerEntry separates the FIRST `pass1-ledger:<digest>` entry from the
// keys of an extra_trusted_keys value. A second such entry stays among the
// keys, where checkExtraKeys refuses it (it is not a key), so a second digest
// is never silently dropped.
func splitLedgerEntry(v string) (keys, ledger string) {
	var kept []string
	taken := false
	for _, e := range strings.Fields(v) {
		if d, ok := strings.CutPrefix(e, ledgerEntryPrefix); ok && !taken {
			ledger, taken = d, true
			continue
		}
		kept = append(kept, e)
	}
	return strings.Join(kept, " "), ledger
}

func fromEnv() Inputs {
	g := os.Getenv
	extraKeys, pass1Ledger := splitLedgerEntry(g("IN_EXTRA_KEYS"))
	in := Inputs{
		OCITo: g("IN_OCI_TO"), DistFrom: g("IN_DIST_FROM"), OverlayRef: g("IN_OVERLAY_REF"),
		SeedDist: g("IN_SEED_DIST"), MirrorFrom: g("IN_MIRROR_FROM"), SourceMirror: g("IN_SOURCE_MIRROR"),
		Glibc: g("IN_GLIBC"), Versions: g("IN_VERSIONS"), ExtraKeys: extraKeys,
		Pass1Ledger: pass1Ledger, SourceKeys: g("IN_SOURCE_KEYS"), RequireOrigin: g("IN_REQUIRE_ORIGIN"), Lock: g("IN_LOCK"), Recipes: g("IN_RECIPES"),
		MaxVersions: g("IN_MAX_VERSIONS"), RunID: g("GITHUB_RUN_ID"), HaveZpkgKey: g("HAVE_ZPKG_KEY") == "true", Verify: g("ZPKG_VERIFY"),
		Flags: map[string]string{}, Runner: g("IN_RUNNER"),
	}
	for _, n := range []string{"FORCE", "REBUILD", "NO_CLOSURE", "PIN_TO_DEPENDENTS", "CLEAN_BUILD_ROOT", "BOOTSTRAP", "TEST_ONLY", "SOVEREIGN"} {
		in.Flags[strings.ToLower(n)] = g("IN_" + n)
	}
	return in
}

// RootCmd builds the command; tests drive it with SetArgs, SetOut and SetErr.
func RootCmd() *cobra.Command {
	var envFile string
	var checkOnly, noKeyCheck, publishEnv bool
	var lane, lanPlatform, platform, arch string
	cmd := &cobra.Command{
		Use:          "inputcheck [--check-only] [--no-key-check] [--github-env FILE] | --lane DEST | --lan-registry PLATFORM",
		Short:        "validate the dispatch inputs read from IN_* and export them to $GITHUB_ENV",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if cmd.Flags().Changed("lan-registry") {
				hp, ok := LANRegistry(lanPlatform)
				if !ok {
					return fmt.Errorf("no LAN registry is reachable from platform %q", lanPlatform)
				}
				fmt.Fprintln(cmd.OutOrStdout(), hp)
				return nil
			}
			if cmd.Flags().Changed("lane") {
				if lane != "" && (!registryRe.MatchString(lane) || strings.ContainsAny(lane, "\n\r")) {
					return badChars("lane destination", lane, "an oci:// registry made of A-Za-z0-9./:_@-")
				}
				fmt.Fprintln(cmd.OutOrStdout(), PublishLane(lane))
				return nil
			}
			in := fromEnv()
			in.NoKeyCheck = noKeyCheck
			in.Platform = platform
			in.Matrix, in.Arch = cmd.Flags().Changed("arch"), arch
			res, err := Validate(in)
			if err != nil {
				fmt.Fprintf(cmd.ErrOrStderr(), "::error::%v\n", err)
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "inputs valid; publishing to %s\n", redact(res.Effective))
			if checkOnly {
				return nil
			}
			if envFile == "" {
				return errors.New("no --github-env and $GITHUB_ENV is empty")
			}
			env := res.Env
			if publishEnv {
				env = publishOnly(env)
			}
			return writeEnv(envFile, env)
		},
	}
	cmd.Flags().BoolVar(&publishEnv, "publish-env", false, "export only what a publish job reads (PUBLISH_TO, EXTRA_KEYS, SIGN_PROD, PUBLISH_LANE): a job that builds nothing is not handed OVERLAY_URL, DIST_FROM or SEED_*")
	cmd.Flags().StringVar(&envFile, "github-env", os.Getenv("GITHUB_ENV"), "file the validated variables are appended to")
	cmd.Flags().BoolVar(&checkOnly, "check-only", false, "validate and write nothing")
	cmd.Flags().BoolVar(&noKeyCheck, "no-key-check", false, "do not refuse a go-zpkg destination for want of HAVE_ZPKG_KEY (the self-hosted build job holds no secret; a hosted job checks it)")
	cmd.Flags().StringVar(&lanPlatform, "lan-registry", "", "print the host:port of the LAN registry reachable from runners of a platform (linux/x86-64, linux/aarch64) and exit; fails for a platform with none")
	cmd.Flags().StringVar(&platform, "platform", "", "the job's platform (linux/x86-64, linux/aarch64): a LAN destination must be that platform's registry")
	cmd.Flags().StringVar(&arch, "arch", "", "the dispatch's arch input (blank = every platform of the matrix): where no single platform exists yet, every platform it selects must reach the LAN registries named by oci_to, dist_from and seed_dist")
	cmd.Flags().StringVar(&lane, "lane", "", "print the publish lane (none, lan or hosted) of an oci:// destination and exit")
	return cmd
}
