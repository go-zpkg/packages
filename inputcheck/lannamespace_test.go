package main

import (
	"strings"
	"testing"
)

// A LAN registry's ACL lets anonymous users create only under lanWriteGlob
// (go-zpkg/packages#554). The incident: oci_to=…:5111/seed/pass1 passed
// inputcheck, built 44 packages for 3 hours and published 0.
func TestLANNamespaceAllowedIsTheFirstSegmentAgainstTheGlob(t *testing.T) {
	for dest, want := range map[string]bool{
		"oci://http://157.136.251.172:5111/seed-pass1":          true,
		"oci://http://157.136.251.172:5111/seed-pass1/packages": true,
		"oci://http://10.46.81.1:5111/seed-x/a/b":               true,
		"oci://http://157.136.251.172:5111/seed/pass1":          false,
		"oci://http://157.136.251.172:5111/seed":                false,
		"oci://http://157.136.251.172:5111/seedy":               false,
		"oci://http://157.136.251.172:5111/seed-":               false,
		"oci://http://157.136.251.172:5111/seed-/a":             false,
		"oci://http://157.136.251.172:5111/x/seed-a":            false,
		"oci://http://10.46.81.1:5111/go-zpkg-packages":         false,
		"oci://http://10.46.81.1:5111":                          false,
	} {
		if got := lanNamespaceAllowed(dest); got != want {
			t.Errorf("lanNamespaceAllowed(%q) = %v, want %v", dest, got, want)
		}
	}
}

func TestALANOciToOutsideTheWritableNamespaceIsRefusedWithACode(t *testing.T) {
	for _, dest := range []string{
		"oci://http://157.136.251.172:5111/seed/pass1",
		"oci://http://10.46.81.1:5111/packages",
	} {
		in := okTo(dest)
		_, err := Validate(in)
		if err == nil || codeOf(err) != codeLANNamespaceDenied {
			t.Fatalf("%s: err = %v, want %s", dest, err, codeLANNamespaceDenied)
		}
		for _, want := range []string{"oci_to", dest, "seed-*", "#554", "fresh namespace", "/seed-"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: message %q lacks %q", dest, err, want)
			}
		}
	}
	// The corrected example is itself accepted.
	_, err := Validate(okTo("oci://http://157.136.251.172:5111/seed-pass1"))
	if err != nil {
		t.Errorf("the example namespace is refused: %v", err)
	}
	_, err = Validate(okTo("oci://http://157.136.251.172:5111/seed/pass1"))
	if !strings.Contains(err.Error(), "oci://http://157.136.251.172:5111/seed-pass1-YYYYMMDD") {
		t.Errorf("the corrected example is wrong: %v", err)
	}
}

func TestASeedDistOnALANRegistryIsJudgedLikeOciTo(t *testing.T) {
	in := ok()
	in.Flags["test_only"] = ""
	in.SeedDist = "oci://http://157.136.251.172:5111/seed/pass1"
	_, err := Validate(in)
	if err == nil || codeOf(err) != codeLANNamespaceDenied || !strings.Contains(err.Error(), "seed_dist") {
		t.Fatalf("err = %v, want %s on seed_dist", err, codeLANNamespaceDenied)
	}
	in.SeedDist = "oci://http://157.136.251.172:5111/seed-pass1"
	if _, err := Validate(in); err != nil {
		t.Errorf("seed_dist under seed-*: %v", err)
	}
}

// Loopback and hosted registries have no such ACL, and dist_from is only read.
func TestTheNamespaceRuleDoesNotJudgeLoopbackHostedOrReads(t *testing.T) {
	for _, dest := range []string{
		"oci://127.0.0.1:5000/seed/pass1",
		"oci://localhost:5000/anything",
		"oci://ghcr.io/go-zpkg/smoke",
	} {
		if err := checkLANNamespace("oci_to", dest); err != nil {
			t.Errorf("%s: %v", dest, err)
		}
	}
	in := okTo("oci://http://157.136.251.172:5111/seed-pass1")
	in.DistFrom = "oci://http://157.136.251.172:5111/seed/pass1"
	if _, err := Validate(in); err != nil {
		t.Errorf("a read-only dist_from outside seed-* was refused: %v", err)
	}
}

// Any spelling of a LAN registry other than the canonical one used to skip every
// LAN rule (isLANRegistry is an exact prefix match): each is refused now, and a
// LAN-looking host that cannot be parsed is refused, never passed.
func TestEverySpellingOfALANRegistryIsJudged(t *testing.T) {
	for _, dest := range []string{
		"oci://157.136.251.172:5111/x/packages",
		"oci://https://157.136.251.172:5111/seed-a",
		"oci://HTTP://157.136.251.172:5111/seed-a",
		"oci://HtTpS://10.46.81.1:5111/seed-a",
		"oci://http://157.136.251.172:05111/seed-a",
		"oci://http://10.46.81.1:005111/seed-a",
		"oci://http://157.136.251.172:5111/seed-",
		"oci://http://157.136.251.172:5111",
		"oci://http://157.136.251.172/seed-a",
		"oci://http://157.136.251.172:/seed-a",
		"oci://http://157.136.251.172:abc/seed-a",
		"oci://http://157.136.251.172:+5111/seed-a",
		"oci://http://157.136.251.172:99999/seed-a",
		"oci://http://user@157.136.251.172:5111/seed-a",
		"oci://http://user:s3cret@10.46.81.1:5111/seed-a",
		"oci://user@157.136.251.172:5111/seed-a",
	} {
		err := checkLANNamespace("oci_to", dest)
		if err == nil || codeOf(err) != codeLANNamespaceDenied {
			t.Errorf("%s: err = %v, want %s", dest, err, codeLANNamespaceDenied)
			continue
		}
		if strings.Contains(err.Error(), "s3cret") {
			t.Errorf("%s: the refusal echoes the credential: %v", dest, err)
		}
	}
	_, err := Validate(okTo("oci://157.136.251.172:5111/seed-a"))
	if err == nil || codeOf(err) != codeLANNamespaceDenied {
		t.Errorf("Validate: err = %v, want %s", err, codeLANNamespaceDenied)
	}
	for _, dest := range []string{
		"oci://http://157.136.251.172:5112/x",
		"oci://http://157.136.251.173:5111/x",
		"oci://http://10.46.81.1x:5111/x",
		"oci://http://user@ghcr.io/x",
		"http://157.136.251.172:5111/x",
	} {
		if err := checkLANNamespace("oci_to", dest); err != nil {
			t.Errorf("%s: %v", dest, err)
		}
	}
}
