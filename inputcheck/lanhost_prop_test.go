package main

import (
	"strings"
	"testing"
)

const hex64 = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// Whatever the scheme, the userinfo, the host and the path, a destination whose
// userinfo holds SECRET never has it echoed by a refusal. The destination goes
// through the three fields that carry one.
func TestNoSpellingOfADestinationLeaksItsUserinfo(t *testing.T) {
	schemes := []string{"", "http://", "oci://", "oci://http://", "oci://https://", "oci://http://http://", "OCI://HTTP://"}
	users := []string{"SECRET", "u:SECRET", "SECRET:p", "u:SE/CRET", "SECRET@a", "u:SECRET:x", "u:SEC%40RET"}
	hosts := []string{"registry:5000", "ghcr.io:443", "ghcr.io", "go-pkgx.io", "go-zpkg.io", "157.136.251.172:5111", "10.46.81.1:5111", "127.0.0.1:5000", "[::1]:5000", "0235.136.251.172:5111", "sha256:" + hex64}
	paths := []string{"", "/", "/x", "/seed-a/x", "/x y", "/x@sha256:" + hex64}
	n := 0
	for _, sc := range schemes {
		for _, u := range users {
			for _, h := range hosts {
				for _, p := range paths {
					dest := sc + u + "@" + h + p
					for field, in := range map[string]Inputs{
						"oci_to": okTo(dest),
						"dist_from": func() Inputs {
							i := okTo("oci://127.0.0.1:5000/out")
							i.DistFrom = dest
							return i
						}(),
						"seed_dist": func() Inputs {
							i := okTo("oci://127.0.0.1:5000/out")
							i.SeedDist = dest
							return i
						}(),
					} {
						n++
						if _, err := Validate(in); err != nil && strings.Contains(err.Error(), "SECRET") {
							t.Errorf("%s %q: the refusal echoes the credential: %v", field, dest, err)
						}
					}
				}
			}
		}
	}
	if n == 0 {
		t.Fatal("no destination was tried")
	}
}
