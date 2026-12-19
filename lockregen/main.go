// Command lockregen regenerates a seed lock and its .sources sidecar with the
// roots the lock itself names, so the procedure is written down once: in the
// lock's header, not again in a workflow and again in builder/README.md.
//
//	lockregen --lock locks/seed-pass2.lock.hcl --zpkb "$ZPKB" \
//	  --pantry-dir P --overlay-dir O --overrides overrides --out-dir OUT
//
// It writes OUT/<lock name> and OUT/<lock name>.sources by running
// `zpkb lock -sources -o ... -recipe-dir P -overlay O -overrides overrides
// <roots of the lock>`. The pantry and overlay checkouts are made by
// lockcheckout at the commits the header names; this program does not touch
// the network itself, zpkb does, to read the source archives from their own
// hosts (go-zpkg/packages#610).
//
// The lock path is data (a workflow input): it must sit directly under locks/,
// end in .lock.hcl and contain no "..", no backslash and no second slash.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/go-zpkg/artifact"
)

// osExit is a seam so a test can exercise main without ending the process.
var osExit = os.Exit

// runZpkb runs the zpkb binary; a test replaces it.
var runZpkb = func(bin string, args []string, stdout, stderr io.Writer) error {
	c := exec.Command(bin, args...)
	c.Stdout, c.Stderr = stdout, stderr
	return c.Run()
}

func main() {
	osExit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// validLockPath refuses everything but locks/<name>.lock.hcl.
func validLockPath(p string) error {
	switch {
	case !strings.HasPrefix(p, "locks/"):
		return fmt.Errorf("lock %q is not under locks/", p)
	case !strings.HasSuffix(p, ".lock.hcl"):
		return fmt.Errorf("lock %q does not end in .lock.hcl", p)
	case strings.Contains(p, ".."):
		return fmt.Errorf("lock %q contains ..", p)
	case strings.ContainsAny(p, "\\\x00\n"):
		return fmt.Errorf("lock %q contains a forbidden character", p)
	case strings.Contains(strings.TrimPrefix(p, "locks/"), "/"):
		return fmt.Errorf("lock %q is not directly under locks/", p)
	case len(p) == len("locks/")+len(".lock.hcl"):
		return fmt.Errorf("lock %q has no name", p)
	}
	return nil
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("lockregen", flag.ContinueOnError)
	fs.SetOutput(stderr)
	lockPath := fs.String("lock", "", "the lock to regenerate, locks/<name>.lock.hcl (required)")
	zpkb := fs.String("zpkb", "", "the zpkb binary (required)")
	pantryDir := fs.String("pantry-dir", "", "pantry checkout at the lock's commit (required)")
	overlayDir := fs.String("overlay-dir", "", "overlay checkout at the lock's commit (required)")
	overrides := fs.String("overrides", "overrides", "directory of logical recipe overrides")
	outDir := fs.String("out-dir", "", "where the regenerated files go (required)")
	validateOnly := fs.Bool("validate-only", false, "only check that --lock is an acceptable path, before anything else reads it")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *validateOnly {
		if err := validLockPath(*lockPath); err != nil {
			fmt.Fprintln(stderr, "lockregen:", err)
			return 2
		}
		return 0
	}
	if *lockPath == "" || *zpkb == "" || *pantryDir == "" || *overlayDir == "" || *outDir == "" {
		fmt.Fprintln(stderr, "lockregen: --lock, --zpkb, --pantry-dir, --overlay-dir and --out-dir are required")
		return 2
	}
	if err := validLockPath(*lockPath); err != nil {
		fmt.Fprintln(stderr, "lockregen:", err)
		return 2
	}
	l, err := artifact.ReadLock(*lockPath)
	if err != nil {
		fmt.Fprintln(stderr, "lockregen:", err)
		return 2
	}
	if len(l.Roots) == 0 {
		fmt.Fprintln(stderr, "lockregen: the lock names no roots, so there is nothing to regenerate from")
		return 2
	}
	for _, r := range l.Roots {
		if strings.HasPrefix(r, "-") {
			fmt.Fprintf(stderr, "lockregen: root %q would be read as a flag\n", r)
			return 2
		}
	}
	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		fmt.Fprintln(stderr, "lockregen:", err)
		return 2
	}
	out := filepath.Join(*outDir, filepath.Base(*lockPath))
	zargs := append([]string{"lock", "-sources", "-o", out,
		"-recipe-dir", *pantryDir, "-overlay", *overlayDir, "-overrides", *overrides}, l.Roots...)
	if err := runZpkb(*zpkb, zargs, stdout, stderr); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			fmt.Fprintf(stderr, "lockregen: zpkb lock exited %d; no artifact is a result\n", ee.ExitCode())
		} else {
			fmt.Fprintln(stderr, "lockregen:", err)
		}
		return 1
	}
	for _, f := range []string{out, out + ".sources"} {
		if st, err := os.Stat(f); err != nil || st.Size() == 0 {
			fmt.Fprintf(stderr, "lockregen: zpkb succeeded but %s is missing or empty\n", f)
			return 1
		}
	}
	fmt.Fprintf(stdout, "lockregen: wrote %s and %s.sources from %d roots\n", out, out, len(l.Roots))
	return 0
}
