package main

import (
	"os"
	"strings"
	"testing"
)

func readText(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// stepOf returns the text of the workflow step whose `- name:` line contains
// name, up to the next step.
func stepOf(t *testing.T, wf, name string) string {
	t.Helper()
	i := strings.Index(wf, "- name: "+name)
	if i < 0 {
		t.Fatalf("no step %q", name)
	}
	rest := wf[i+1:]
	if j := strings.Index(rest, "\n      - "); j >= 0 {
		return rest[:j]
	}
	return rest
}

// ⛔ A SEED PASS MUST NOT BE ABLE TO LOSE ITS SEED, AND NOTHING ELSE MAY GAIN
// ONE. The seed registry reaches the build through two variables inputcheck
// derives from the `bootstrap` input, never through an input of its own.
func TestTheSeedReachesTheBuildOnlyThroughInputcheck(t *testing.T) {
	wf := readText(t, ".github/workflows/build.yml")
	build := stepOf(t, wf, "build + publish this chunk")
	for _, want := range []string{
		"BOOTSTRAP: ${{ env.BOOTSTRAP_HOST }}",
		"SOVEREIGN_SEED_FROM: ${{ env.SEED_FROM }}",
	} {
		if !strings.Contains(build, want) {
			t.Errorf("the build step does not set %q", want)
		}
	}
	// `--bootstrap` takes the raw input nowhere: `seed` would reach it.
	if strings.Contains(build, "BOOTSTRAP: ${{ github.event.inputs.bootstrap }}") {
		t.Error("the build step hands the raw bootstrap input to --bootstrap")
	}
	if strings.Contains(wf, "seed_from") {
		t.Error("a seed_from input would make the seed registry configurable; it is a constant in inputcheck")
	}
}

// sovereign-build.sh refuses a ledger with no seed, so the build step sets the
// ledger only when it sets a seed. Set unconditionally, it stopped every run that
// is not a seed pass before it built anything (run 47498016477, the second pass).
func TestTheBuildStepSetsTheSeedLedgerOnlyWithASeed(t *testing.T) {
	build := stepOf(t, readText(t, ".github/workflows/build.yml"), "build + publish this chunk")
	const want = "SOVEREIGN_SEED_LEDGER: ${{ env.SEED_FROM != '' && format('{0}/seed-ledger.json', runner.temp) || '' }}"
	if !strings.Contains(build, want) {
		t.Errorf("the build step does not tie the ledger to the seed; want %q", want)
	}
	if n := strings.Count(build, "SOVEREIGN_SEED_LEDGER:"); n != 1 {
		t.Errorf("the build step sets SOVEREIGN_SEED_LEDGER %d times, want 1", n)
	}
	// And the script still refuses the half it must refuse.
	if !strings.Contains(readText(t, "builder/sovereign-build.sh"), "SOVEREIGN_SEED_LEDGER is set and no seed is") {
		t.Error("sovereign-build.sh no longer refuses a ledger with no seed")
	}
}

// Inside the chroot only the registry is reachable, so zpkx must resolve its
// +roots from the pantry and overlay mounted there, never over HTTP (run
// 47499521924: `lookup raw.githubusercontent.com ... connection refused`).
func TestTheChrootReadsRecipesFromTheMountedTrees(t *testing.T) {
	sh := readText(t, "builder/sovereign-build.sh")
	for _, want := range []string{
		`mount --bind "$pantry" "$r/pantry"`,
		"export ZPKG_RECIPES=/pantry/projects",
		`mount --bind "$overlay" "$r/overlay"`,
		"export ZPKG_RECIPES_OVERLAY=/overlay/projects",
		"export ZPKG_RECIPES_OVERLAY=none",
	} {
		if !strings.Contains(sh, want) {
			t.Errorf("sovereign-build.sh lacks %q", want)
		}
	}
	// Both are set before zpkx runs, so it never sees the inherited URL.
	exec := strings.Index(sh, `exec chroot "$r" /usr/local/bin/zpkx`)
	for _, set := range []string{"export ZPKG_RECIPES=/pantry/projects", "export ZPKG_RECIPES_OVERLAY=none"} {
		if i := strings.Index(sh, set); i < 0 || exec < 0 || i > exec {
			t.Errorf("%q is not set before zpkx runs in the chroot", set)
		}
	}
}

// A second pass's binaries carry the first pass's seed glibc as their loader, so
// the staging of its build environment must also stage that glibc: the pass-1
// ledger digest inputcheck validated is handed to the REAL `zpkb builder` call
// (the census beside it only counts), and only when there is one.
func TestTheSecondPassStagesTheSeedGlibcItsStubsNameInTheRealBuilderCall(t *testing.T) {
	stage := stepOf(t, readText(t, ".github/workflows/build.yml"), "stage the sovereign rootfs")
	const flag = `${PASS1_LEDGER_SHA256:+--pass1-ledger-sha256 "$PASS1_LEDGER_SHA256"}`
	if n := strings.Count(stage, flag); n != 1 {
		t.Fatalf("%d `zpkb builder` calls pass --pass1-ledger-sha256, want exactly the real one:\n%s", n, stage)
	}
	// The call that builds ends in --container; the flag is the line before it.
	if !strings.Contains(stage, flag+" \\\n            --container") {
		t.Error("the flag is not in the call that builds the rootfs (the one ending in --container)")
	}
}

func TestTheRootfsIsStagedFromTheSeedWithALedgerAndNoDist(t *testing.T) {
	wf := readText(t, ".github/workflows/build.yml")
	stage := stepOf(t, wf, "stage the sovereign rootfs")
	if strings.Count(stage, `${SEED_FROM:+--seed-from "$SEED_FROM"`) != 2 {
		t.Errorf("both the census and the staging read the seed:\n%s", stage)
	}
	if !strings.Contains(stage, `--seed-ledger "$RUNNER_TEMP/seed-ledger.json"`) {
		t.Error("the staging records no ledger")
	}
	// A seed is always recorded: `--seed-from` without `--seed-ledger` is
	// refused ("a seed has one source and is always recorded: no ledger file
	// is set"), which made the census pre-flight a no-op that printed a
	// misleading error on every seed pass.
	if n := strings.Count(stage, `--seed-from "$SEED_FROM" --seed-ledger "$RUNNER_TEMP/seed-ledger.json"`); n != 2 {
		t.Errorf("%d of the 2 `zpkb builder` calls that read the seed carry a ledger:\n%s", n, stage)
	}
	if !strings.Contains(stage, `rm -f "$RUNNER_TEMP/seed-ledger.json"`) {
		t.Error("a stale ledger of an earlier job could survive")
	}
	if strings.Contains(stage, "--dist") {
		t.Error("--dist and --seed-from are refused together")
	}
}

// The LAN lane used to push unsigned artifacts. A seed pass's outputs are read
// back, and verified, by the next pass, so they are signed — with a key minted
// for the run, never one that exists before it.
func TestTheLanLaneSignsWithAnEphemeralKey(t *testing.T) {
	wf := readText(t, ".github/workflows/build.yml")
	pub := stepOf(t, wf, "publish to a LAN or loopback registry")
	if strings.Contains(pub, "--allow-unsigned") {
		t.Error("the LAN lane publishes unsigned again")
	}
	if !strings.Contains(pub, "go run ./seedkey") || !strings.Contains(pub, `--sign "$RUNNER_TEMP/lan-sign.key"`) {
		t.Errorf("the LAN publish does not sign with a key minted for the run:\n%s", pub)
	}
	for _, secret := range []string{"SIGNING_KEY", "OCI_PASSWORD"} {
		if strings.Contains(pub, secret) {
			t.Errorf("the LAN publish step names %s: it holds no secret", secret)
		}
	}
	cat := wf[strings.Index(wf, "- name: publish the catalogue"):]
	if i := strings.Index(cat, "\n      - "); i > 0 {
		cat = cat[:i]
	}
	if !strings.Contains(cat, `--sign "$RUNNER_TEMP/lan-sign.key"`) {
		t.Error("the LAN catalogue is unsigned")
	}
}

// Pass 2 (a pass1-ledger entry) gets no --seed-ledger, so the factory's
// ambient-project gate is off there unless the flag is passed. inputcheck sets
// REQUIRE_AMBIENT on both seed passes; the build step must hand it to the
// factory in the sovereign lane (through the script's "$@", so the preserve-env
// list is untouched) and in the direct lane.
func TestBothSeedPassesHandTheFactoryRequireAmbient(t *testing.T) {
	build := stepOf(t, readText(t, ".github/workflows/build.yml"), "build + publish this chunk")
	const env = "REQUIRE_AMBIENT: ${{ env.REQUIRE_AMBIENT }}"
	if !strings.Contains(build, env) {
		t.Errorf("the build step does not set %q", env)
	}
	const flag = "${REQUIRE_AMBIENT:+--require-ambient}"
	if n := strings.Count(build, flag); n != 2 {
		t.Errorf("the build step passes %q %d times, want 2 (sovereign and direct lane)", flag, n)
	}
	sov := build[strings.Index(build, "builder/sovereign-build.sh"):]
	sov = sov[:strings.Index(sov, "# zpkb runs with")]
	if !strings.Contains(sov, flag) {
		t.Error("the sovereign-build.sh call does not carry --require-ambient to the factory")
	}
	if !strings.Contains(readText(t, "builder/sovereign-build.sh"), `--artifacts /dist "$@"`) {
		t.Error("sovereign-build.sh no longer forwards its extra arguments to the factory")
	}
}

func TestTheSovereignScriptCarriesTheSeedAsPositionalsAndRefusesHalfOfIt(t *testing.T) {
	sh := readText(t, "builder/sovereign-build.sh")
	for _, want := range []string{
		`seedfrom="$6"; seedledger="$7"; netallow="$8"; seedhost="$9"; sourcedir="${10}"; shift 10`,
		`mount -o remount,ro,bind "$r$seedledger"`,
		`zpkx --seed-digest "$seedledger"`,
		`sf=(--seed-ledger "$seedledger" --seed-ledger-sha256 "$seeddigest")`,
		`exec chroot "$r" /usr/local/bin/zpkx "${sd[@]}"`,
		`sd=(--seed-from "$seedfrom" --seed-ledger "$seedledger")`,
		`"$seed_from" "$seed_ledger" "$net_allow" "$seed_ledger_host" "${source_dir:-}" "$@"`,
		"SOVEREIGN_SEED_LEDGER is set and no seed is",
		"the artifacts would not name what they were built with",
	} {
		if !strings.Contains(sh, want) {
			t.Errorf("sovereign-build.sh lacks %q", want)
		}
	}
	// The ledger is NOT in /dist: that is the tree the publish step digests and
	// publish-stage reads.
	if strings.Contains(sh, `"$root/dist/seed-ledger.json"`) {
		t.Error("the ledger is inside the staged tree")
	}
	// The ledger is no longer copied into the rootfs, where zpkx and a recipe
	// could write it.
	if strings.Contains(sh, `cp "$SOVEREIGN_SEED_LEDGER"`) {
		t.Error("the ledger is copied into the rootfs again: it must be mounted read-only")
	}
}
