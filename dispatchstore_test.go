package main

import (
	"strings"
	"testing"
)

// The build skips the LAN source store when `source_mirror` is dispatched
// (even blank), so a scripted seed dispatch that passes `-f source_mirror=`
// silently turns the store off for every pass. The scripts must leave the
// input unset; skipping the store is a by-hand dispatch.
func TestScriptedDispatchesLeaveTheSourceStoreOn(t *testing.T) {
	for _, path := range []string{"seed/dispatch-seed.sh", "seed/dispatch-gen1.sh"} {
		if strings.Contains(readText(t, path), "source_mirror") {
			t.Errorf("%s passes source_mirror: that turns the LAN source store off", path)
		}
	}
}
