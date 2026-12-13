package main

import (
	"strings"
	"testing"
)

// `zpkb lock` without `-overrides overrides` writes a lock that resolves some
// projects to a different spec than every build step of this repository does
// (go-zpkg/packages#587: libcxx.llvm.org 6944e2ca became 9c6e2355), and nothing
// in the lock records the flag was missing. The only record of the procedure is
// builder/README.md, so it must carry the flag in the command itself.
func TestLockRegenerationDocumentsRequiredOverrides(t *testing.T) {
	doc := readText(t, "builder/README.md")
	i := strings.Index(doc, "zpkb lock -sources -o ")
	if i < 0 {
		t.Fatal("builder/README.md no longer shows the `zpkb lock -sources -o` regeneration command")
	}
	end := strings.Index(doc[i:], "`")
	if end < 0 || !strings.Contains(doc[i:i+end], " -overrides overrides ") {
		t.Error("the documented `zpkb lock` command lacks `-overrides overrides`: a lock written without it pins a different spec for the overridden recipes")
	}
}
