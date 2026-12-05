package main

import (
	"strings"
	"testing"
)

// The build script runs the Go gate (./pass2pins) on a second pass before the
// lock is copied in and before the namespace exists, and the code is documented.
// The gate's own behaviour is tested in pass2pins/.
func TestPass2PinsRunsBeforeTheChrootAndIsDocumented(t *testing.T) {
	sh := readText(t, "builder/sovereign-build.sh")
	if strings.Contains(sh, "go run") {
		t.Error("the script must run the built pass2pins binary, never go run (HOME=/root has no Go cache)")
	}
	if !strings.Contains(readText(t, ".github/workflows/build.yml"), "go build -o \"${{ github.workspace }}/bin/pass2pins\" ./pass2pins") {
		t.Error("build.yml does not build the pass2pins binary before the sovereign step")
	}
	gate := strings.Index(sh, `"$PASS2PINS" "$pins_lock"`)
	copyLock := strings.Index(sh, `cp "$LOCK" "$root/lock.hcl"`)
	unshare := strings.Index(sh, "unshare --mount --pid --fork")
	if gate < 0 || copyLock < 0 || unshare < 0 || gate > copyLock || gate > unshare {
		t.Fatalf("the pins gate does not run before the lock copy and the unshare (gate %d, copy %d, unshare %d)", gate, copyLock, unshare)
	}
	if !strings.Contains(sh, `"${RECIPES:-}"`) {
		t.Error("the gate is not given RECIPES as one argument")
	}
	if !strings.Contains(readText(t, "builder/README.md"), "`PASS2-UNPINNED`") {
		t.Error("builder/README.md does not document PASS2-UNPINNED")
	}
}
