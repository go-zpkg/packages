package main

import (
	"bytes"
	"strings"
	"testing"
)

// The two lanes, exactly: each registry is a LAN lane, as a bare host, with a
// repository path, and nothing that merely resembles it is.
func TestPublishLaneAcceptsBothLANRegistriesExactly(t *testing.T) {
	for dest, want := range map[string]string{
		"oci://http://157.136.251.172:5111":                 "lan",
		"oci://http://157.136.251.172:5111/seed-x/packages": "lan",
		"oci://http://10.46.81.1:5111":                      "lan",
		"oci://http://10.46.81.1:5111/seed-x/packages":      "lan",
		"oci://http://10.46.81.1:51111/seed-x":              "hosted",
		"oci://http://10.46.81.1:5111x/seed-x":              "hosted",
		"oci://http://10.46.81.10:5111/seed-x":              "hosted",
		"oci://http://10.46.81.2:5111/seed-x":               "hosted",
		"oci://https://10.46.81.1:5111/seed-x":              "hosted",
		"oci://http://157.136.251.173:5111/seed-x":          "hosted",
		"oci://http://157.136.251.172:5111.evil.example/x":  "hosted",
		"oci://http://10.46.81.1:5111.evil.example/x":       "hosted",
		"oci://ghcr.io/go-zpkg/packages":                    "hosted",
		"":                                                  "none",
	} {
		if got := PublishLane(dest); got != want {
			t.Errorf("PublishLane(%q) = %q, want %q", dest, got, want)
		}
	}
}

func TestLANRegistryByPlatform(t *testing.T) {
	for platform, want := range map[string]string{
		"linux/x86-64":  "157.136.251.172:5111",
		"x86-64":        "157.136.251.172:5111",
		"linux/aarch64": "10.46.81.1:5111",
		"aarch64":       "10.46.81.1:5111",
	} {
		if got, ok := LANRegistry(platform); !ok || got != want {
			t.Errorf("LANRegistry(%q) = %q,%v, want %q", platform, got, ok, want)
		}
	}
	for _, p := range []string{"linux/s390x", "darwin/aarch64x", "", "linux/"} {
		if got, ok := LANRegistry(p); ok {
			t.Errorf("LANRegistry(%q) = %q, want none", p, got)
		}
	}
}

func TestLANRegistryFlag(t *testing.T) {
	run := func(p string) (string, error) {
		var out bytes.Buffer
		cmd := RootCmd()
		cmd.SetOut(&out)
		cmd.SetErr(&bytes.Buffer{})
		cmd.SetArgs([]string{"--lan-registry", p})
		err := cmd.Execute()
		return strings.TrimSpace(out.String()), err
	}
	if got, err := run("linux/aarch64"); err != nil || got != "10.46.81.1:5111" {
		t.Errorf("aarch64: %q, %v", got, err)
	}
	if got, err := run("linux/x86-64"); err != nil || got != "157.136.251.172:5111" {
		t.Errorf("x86-64: %q, %v", got, err)
	}
	if got, err := run("linux/s390x"); err == nil || got != "" {
		t.Errorf("s390x: want an error and no output, got %q, %v", got, err)
	}
}

// A second pass may be given either registry as its one network endpoint.
func TestLANEndpointsAcceptBothRegistries(t *testing.T) {
	got, err := lanEndpoints("oci://http://10.46.81.1:5111/seed-a oci://http://157.136.251.172:5111/seed-b")
	if err != nil || got != "10.46.81.1:5111,157.136.251.172:5111" {
		t.Errorf("lanEndpoints = %q, %v", got, err)
	}
}

// A LAN destination must be the registry of the job's own platform: the pools
// are not routed to each other (go-zpkg/packages#554, #557 review).
func TestValidateRefusesLANRegistryOfAnotherPlatform(t *testing.T) {
	const amd, arm = "oci://http://157.136.251.172:5111/seed/pass1", "oci://http://10.46.81.1:5111/seed/pass1"
	for _, c := range []struct {
		platform, dest string
		refused        bool
	}{
		{"linux/x86-64", amd, false},
		{"linux/aarch64", arm, false},
		{"linux/x86-64", arm, true},
		{"linux/aarch64", amd, true},
		{"", arm, false},
		{"linux/s390x", arm, false},
		{"linux/x86-64", "oci://ghcr.io/go-zpkg/packages", false},
		{"linux/aarch64", "oci://127.0.0.1:5000/x", false},
	} {
		in := okTo(c.dest)
		in.Platform = c.platform
		_, err := Validate(in)
		if c.refused != (err != nil) {
			t.Errorf("platform %q dest %q: err = %v, refused want %v", c.platform, c.dest, err, c.refused)
		}
		if c.refused && err != nil && !strings.Contains(err.Error(), "cannot reach") {
			t.Errorf("platform %q dest %q: unhelpful error %v", c.platform, c.dest, err)
		}
	}
}

func TestPlatformFlagReachesValidate(t *testing.T) {
	t.Setenv("IN_OCI_TO", "oci://http://10.46.81.1:5111/seed/pass1")
	t.Setenv("IN_DIST_FROM", defaultDist)
	run := func(p string) error {
		cmd := RootCmd()
		cmd.SetOut(&bytes.Buffer{})
		cmd.SetErr(&bytes.Buffer{})
		cmd.SetArgs([]string{"--check-only", "--no-key-check", "--platform", p})
		return cmd.Execute()
	}
	if err := run("linux/aarch64"); err != nil {
		t.Errorf("arm64 with the arm64 registry: %v", err)
	}
	if err := run("linux/x86-64"); err == nil {
		t.Error("amd64 with the arm64 registry was accepted")
	}
}

// Every input that names a registry is judged against the platform, not only
// the destination: a DIST_FROM or SEED_DIST of the other pool is as unreachable
// (go-zpkg/packages#554 follow-ups).
func TestValidateJudgesDistFromAndSeedDistAgainstThePlatform(t *testing.T) {
	const amd, arm = "oci://http://157.136.251.172:5111/seed/pass1", "oci://http://10.46.81.1:5111/seed/pass1"
	for _, c := range []struct {
		platform, distFrom, seedDist string
		field                        string // the refusal's field, "" = accepted
	}{
		{"linux/x86-64", amd, "", ""},
		{"linux/x86-64", arm, "", "dist_from"},
		{"linux/aarch64", amd, "", "dist_from"},
		{"linux/aarch64", arm, "", ""},
		{"linux/aarch64", defaultDist, "", ""},
		{"linux/x86-64", "", amd, ""},
		{"linux/x86-64", "", arm, "seed_dist"},
		{"linux/aarch64", "", amd, "seed_dist"},
		{"", arm, "", ""},
	} {
		in := okTo("oci://127.0.0.1:5000/x")
		in.DistFrom, in.SeedDist, in.Platform = c.distFrom, c.seedDist, c.platform
		if c.seedDist != "" {
			in.OCITo = ""
		}
		_, err := Validate(in)
		switch {
		case c.field == "" && err != nil:
			t.Errorf("%+v: refused: %v", c, err)
		case c.field != "" && (err == nil || !strings.Contains(err.Error(), c.field+" '") || !strings.Contains(err.Error(), "cannot reach")):
			t.Errorf("%+v: want a %s refusal, got %v", c, c.field, err)
		}
	}
}

func TestPlatformsOf(t *testing.T) {
	for _, c := range []struct {
		in   Inputs
		want string
	}{
		{Inputs{}, ""},
		{Inputs{Arch: "aarch64"}, ""},
		{Inputs{Platform: "linux/aarch64", Matrix: true}, "linux/aarch64"},
		{Inputs{Matrix: true}, "linux/x86-64 linux/aarch64"},
		{Inputs{Matrix: true, Arch: "aarch64"}, "linux/aarch64"},
		{Inputs{Matrix: true, Arch: "s390x"}, "linux/s390x"},
	} {
		if got := strings.Join(platformsOf(c.in), " "); got != c.want {
			t.Errorf("platformsOf(%+v) = %q, want %q", c.in, got, c.want)
		}
	}
}

// With arch blank the matrix runs both pools, so a LAN registry (one pool's
// own) is refused up front instead of failing one leg an hour in.
func TestBlankArchRefusesAnyLANRegistryUpFront(t *testing.T) {
	const amd, arm = "oci://http://157.136.251.172:5111/seed/pass1", "oci://http://10.46.81.1:5111/seed/pass1"
	for _, c := range []struct {
		arch, dest string
		refused    bool
	}{
		{"", amd, true},
		{"", arm, true},
		{"x86-64", amd, false},
		{"x86-64", arm, true},
		{"aarch64", arm, false},
		{"aarch64", amd, true},
		{"s390x", arm, false},
		{"", "oci://ghcr.io/go-zpkg/packages", false},
		{"", "oci://127.0.0.1:5000/x", false},
	} {
		in := okTo(c.dest)
		in.Matrix, in.Arch = true, c.arch
		_, err := Validate(in)
		if c.refused != (err != nil) {
			t.Errorf("arch %q dest %q: err = %v, refused want %v", c.arch, c.dest, err, c.refused)
		}
		if c.refused && c.arch == "" && err != nil && !strings.Contains(err.Error(), "arch is blank") {
			t.Errorf("arch %q dest %q: the refusal does not explain the blank arch: %v", c.arch, c.dest, err)
		}
		if c.refused && c.arch != "" && err != nil && strings.Contains(err.Error(), "arch is blank") {
			t.Errorf("arch %q dest %q: blank-arch hint on a named arch: %v", c.arch, c.dest, err)
		}
	}
	// A leg's own platform wins over the matrix, and gets no blank-arch hint.
	in := okTo(arm)
	in.Matrix, in.Platform = true, "linux/x86-64"
	if _, err := Validate(in); err == nil || strings.Contains(err.Error(), "arch is blank") {
		t.Errorf("leg refusal: %v", err)
	}
}

func TestArchFlagReachesValidate(t *testing.T) {
	t.Setenv("IN_OCI_TO", "oci://http://10.46.81.1:5111/seed/pass1")
	t.Setenv("IN_DIST_FROM", defaultDist)
	run := func(args ...string) error {
		cmd := RootCmd()
		cmd.SetOut(&bytes.Buffer{})
		cmd.SetErr(&bytes.Buffer{})
		cmd.SetArgs(append([]string{"--check-only", "--no-key-check"}, args...))
		return cmd.Execute()
	}
	if err := run("--arch", "aarch64"); err != nil {
		t.Errorf("arm64 matrix with the arm64 registry: %v", err)
	}
	if err := run("--arch", ""); err == nil {
		t.Error("blank arch with a LAN registry was accepted")
	}
	if err := run("--arch", "x86-64"); err == nil {
		t.Error("amd64 matrix with the arm64 registry was accepted")
	}
	if err := run(); err != nil {
		t.Errorf("no --arch (not a matrix check): %v", err)
	}
}

func TestArchIsBlankOrOneKnownArchitecture(t *testing.T) {
	for arch, refused := range map[string]bool{
		"": false, "x86-64": false, "aarch64": false, "s390x": false,
		"64": true, "86-64": true, "x86": true, "aarch": true, "X86-64": true, "x86-64 ": true,
	} {
		in := okTo("oci://127.0.0.1:5000/x")
		in.Matrix, in.Arch = true, arch
		_, err := Validate(in)
		if refused != (err != nil) {
			t.Errorf("arch %q: err = %v, refused want %v", arch, err, refused)
		}
	}
	// Not a matrix check: nothing judges the arch.
	in := okTo("oci://127.0.0.1:5000/x")
	in.Arch = "64"
	if _, err := Validate(in); err != nil {
		t.Errorf("arch without --arch: %v", err)
	}
}

// runner=github puts every leg on a hosted runner: no LAN registry is reachable.
func TestGithubRunnerRefusesEveryLANRegistry(t *testing.T) {
	const amd, arm = "oci://http://157.136.251.172:5111/seed/p", "oci://http://10.46.81.1:5111/seed/p"
	for _, c := range []struct {
		runner, oci, from, seed string
		field                   string
	}{
		{"github", amd, "", "", "oci_to"},
		{"github", arm, "", "", "oci_to"},
		{"github", "oci://127.0.0.1:5000/x", arm, "", "dist_from"},
		{"github", "", "", amd, "seed_dist"},
		{"github", "oci://ghcr.io/go-zpkg/smoke", defaultDist, "", ""},
		{"github", "oci://127.0.0.1:5000/x", "", "", ""},
		{"", amd, "", "", ""},
		{"self", amd, "", "", ""},
	} {
		in := okTo(c.oci)
		in.DistFrom, in.SeedDist, in.Runner = c.from, c.seed, c.runner
		_, err := Validate(in)
		switch {
		case c.field == "" && err != nil:
			t.Errorf("%+v: refused: %v", c, err)
		case c.field != "" && (err == nil || !strings.Contains(err.Error(), c.field+" '") || !strings.Contains(err.Error(), "runner=github")):
			t.Errorf("%+v: want a %s refusal, got %v", c, c.field, err)
		}
	}
}

func TestRunnerReachesValidateFromTheEnvironment(t *testing.T) {
	t.Setenv("IN_OCI_TO", "oci://http://10.46.81.1:5111/seed/pass1")
	t.Setenv("IN_DIST_FROM", defaultDist)
	t.Setenv("IN_RUNNER", "github")
	cmd := RootCmd()
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"--check-only", "--no-key-check"})
	if err := cmd.Execute(); err == nil {
		t.Error("runner=github with a LAN registry was accepted")
	}
}
