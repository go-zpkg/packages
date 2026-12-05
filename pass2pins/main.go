// Command pass2pins is the PASS2-UNPINNED gate.
//
// A second pass runs recipe code in a network namespace whose only reachable
// registry is the first pass's. What it builds must therefore be what was named,
// not "the newest the registry holds today": every package it builds needs an
// EXACT pin in the lock. This program reads the lock with artifact's own parser
// (ReadLock) and judges each pin with artifact's own predicate (LockPin.Exact),
// so the gate cannot disagree with the lock reader about what a pin is, and the
// grammar of "exact" lives once, in go-zpkg/artifact.
//
//	pass2pins <lock> [projects...]
//
// Each project argument is a whitespace separated list (the RECIPES list, passed
// as ONE argument). With none, every pin of the lock is judged (a locked dispatch
// without recipes builds the whole lock). It exits 3, printing
// `::error::PASS2-UNPINNED: ...` and naming each bad project, when the lock is
// missing, unreadable (a lock the parser refuses pins nothing), or any judged
// project is absent from it or not pinned to one exact release. A project is
// matched by its whole name. A duplicate key is NOT refused by the parser: the
// last one wins, as in zpkb, and the gate judges that same winning pin.
//
// builder/sovereign-build.sh runs the BUILT binary (path in PASS2PINS, never
// `go run`: the build runs with HOME=/root, where Go cannot create its cache)
// BEFORE the lock is copied in and before the chroot or the unshare, so a
// floating build never starts. A refusal's exit code 3 is the script's own.
package main

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/go-zpkg/artifact"
	"github.com/spf13/cobra"
)

// exitUnpinned is the exit code of a refusal.
const exitUnpinned = 3

var osExit = os.Exit

func main() { osExit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	code := 0
	cmd := RootCmd(&code)
	cmd.SetArgs(args)
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)
	if err := cmd.Execute(); err != nil {
		if code == 0 {
			code = 1
		}
	}
	return code
}

// RootCmd is the command; *code receives exitUnpinned on a refusal.
func RootCmd(code *int) *cobra.Command {
	return &cobra.Command{
		Use:          "pass2pins <lock> [projects...]",
		Short:        "refuse a second pass whose lock does not pin every project it builds exactly",
		Args:         cobra.MinimumNArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			msg := judge(args[0], args[1:])
			if msg != "" {
				fmt.Fprintf(cmd.ErrOrStderr(), "::error::PASS2-UNPINNED: %s\n", msg)
				*code = exitUnpinned
				return fmt.Errorf("PASS2-UNPINNED")
			}
			fmt.Fprintf(cmd.OutOrStdout(), "pass 2 pins: every project is pinned exactly in %s\n", args[0])
			return nil
		},
	}
}

// judge returns "" when the lock pins every judged project exactly, else the
// reason, naming each bad project.
func judge(lock string, recipes []string) string {
	if lock == "" {
		return "a second pass names no lock, so nothing it builds is pinned; give a lock with an exact pin per project"
	}
	if _, err := os.Stat(lock); err != nil {
		return fmt.Sprintf("no lock at %s, so nothing it builds is pinned", lock)
	}
	l, err := artifact.ReadLock(lock)
	if err != nil {
		return fmt.Sprintf("the lock %s cannot be read, so it pins nothing: %v", lock, err)
	}
	var want []string
	for _, a := range recipes {
		want = append(want, strings.Fields(a)...)
	}
	byName := make(map[string]artifact.LockPin, len(l.Pins))
	for _, p := range l.Pins {
		byName[p.Project] = p
	}
	var bad []string
	if len(want) == 0 {
		// ReadLock refuses a lock with no pin, so l.Pins is never empty here.
		for _, p := range l.Pins {
			if p.Exact() != nil {
				bad = append(bad, p.Project)
			}
		}
	} else {
		for _, name := range want {
			if p, ok := byName[name]; !ok || p.Exact() != nil {
				bad = append(bad, name)
			}
		}
	}
	if len(bad) == 0 {
		return ""
	}
	return fmt.Sprintf("no exact pin in %s for: %s", lock, strings.Join(bad, " "))
}
