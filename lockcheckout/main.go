// Command lockcheckout puts the pantry and the overlay at the commits a seed
// lock's header names, so the lock is judged against the recipes it was
// written from and not against whatever the heads are today.
//
// go-zpkg/packages#601 review, finding 4: CI cloned `--depth 1` heads, so a
// build dependency that exists at the lock's commit and was removed at head
// passed the gate and failed the pass, and any upstream recipe change reddened
// an unrelated PR. A verdict that moves with someone else's push is not a
// verdict. The header already says which commits the pass builds from.
//
// A commit that is not 40 lowercase hex digits is refused before git is asked
// anything: the header is data, and it ends up on a command line.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"

	"github.com/go-zpkg/artifact"
)

// osExit is a seam so a test can exercise main without ending the process.
var osExit = os.Exit

// git runs one git command; a test replaces it.
var git = func(args ...string) error {
	out, err := exec.Command("git", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("git %v: %w: %s", args, err, out)
	}
	return nil
}

var fullSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)

func main() {
	osExit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("lockcheckout", flag.ContinueOnError)
	fs.SetOutput(stderr)
	lockPath := fs.String("lock", "", "the lock whose header names the commits (required)")
	pantryDir := fs.String("pantry-dir", "", "where to put the pantry (required, must not exist or be empty)")
	overlayDir := fs.String("overlay-dir", "", "where to put the overlay (required, must not exist or be empty)")
	pantryURL := fs.String("pantry-url", "https://github.com/pkgxdev/pantry", "where the pantry is fetched from")
	overlayURL := fs.String("overlay-url", "https://github.com/go-zpkg/recipes", "where the overlay is fetched from")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *lockPath == "" || *pantryDir == "" || *overlayDir == "" {
		fmt.Fprintln(stderr, "lockcheckout: --lock, --pantry-dir and --overlay-dir are required")
		return 2
	}
	l, err := artifact.ReadLock(*lockPath)
	if err != nil {
		fmt.Fprintln(stderr, "lockcheckout:", err)
		return 2
	}
	for _, c := range []struct{ what, dir, url, sha string }{
		{"pantry", *pantryDir, *pantryURL, l.Pantry},
		{"overlay", *overlayDir, *overlayURL, l.Overlay},
	} {
		if !fullSHA.MatchString(c.sha) {
			fmt.Fprintf(stderr, "lockcheckout: the lock's %s commit %q is not 40 lowercase hex digits\n", c.what, c.sha)
			return 2
		}
		if err := checkout(c.dir, c.url, c.sha); err != nil {
			fmt.Fprintf(stderr, "lockcheckout: %s: %v\n", c.what, err)
			return 1
		}
		fmt.Fprintf(stdout, "lockcheckout: %s at %s in %s\n", c.what, c.sha, c.dir)
	}
	return 0
}

// checkout fetches exactly sha, depth 1, into dir.
func checkout(dir, url, sha string) error {
	for _, a := range [][]string{
		{"init", "-q", "--", dir},
		{"-C", dir, "fetch", "-q", "--depth", "1", "--", url, sha},
		{"-C", dir, "checkout", "-q", "FETCH_HEAD"},
	} {
		if err := git(a...); err != nil {
			return err
		}
	}
	return nil
}
