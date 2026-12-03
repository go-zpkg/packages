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
