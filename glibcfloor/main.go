// Command glibcfloor fails when the runner's glibc is newer than a floor.
//
// Usage: glibcfloor <floor>   e.g. glibcfloor 2.41
//
// The artifacts of a self-hosted amd64 build link against the runner's glibc,
// so a runner image newer than the floor would publish binaries older
// systems cannot load. It reads `getconf GNU_LIBC_VERSION` ("glibc 2.41").
package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

var (
	stdout io.Writer = os.Stdout
	stderr io.Writer = os.Stderr
	osExit           = os.Exit
	// getconf is replaceable by tests.
	getconf = func() (string, error) {
		out, err := exec.Command("getconf", "GNU_LIBC_VERSION").Output()
		return string(out), err
	}
)

// parseVersion reads "2.41" or "2.41.1" into (major, minor).
func parseVersion(s string) (int, int, error) {
	f := strings.Split(strings.TrimSpace(s), ".")
	if len(f) < 2 {
		return 0, 0, fmt.Errorf("version %q: want MAJOR.MINOR", s)
	}
	maj, err := strconv.Atoi(f[0])
	if err != nil {
		return 0, 0, fmt.Errorf("version %q: %w", s, err)
	}
	min, err := strconv.Atoi(f[1])
	if err != nil {
		return 0, 0, fmt.Errorf("version %q: %w", s, err)
	}
	return maj, min, nil
}

// check returns an error when the reported glibc is newer than floor.
func check(report, floor string) (string, error) {
	f := strings.Fields(report)
	if len(f) != 2 || f[0] != "glibc" {
		return "", fmt.Errorf("unexpected GNU_LIBC_VERSION %q (not glibc?)", strings.TrimSpace(report))
	}
	gm, gn, err := parseVersion(f[1])
	if err != nil {
		return "", err
	}
	fm, fn, err := parseVersion(floor)
	if err != nil {
		return "", err
	}
	if gm > fm || (gm == fm && gn > fn) {
		return f[1], fmt.Errorf("runner glibc %s is newer than the floor %s: artifacts built here would not load on a %s system", f[1], floor, floor)
	}
	return f[1], nil
}

func run(args []string) int {
	if len(args) != 1 {
		fmt.Fprintln(stderr, "usage: glibcfloor <floor>")
		return 1
	}
	rep, err := getconf()
	if err != nil {
		fmt.Fprintf(stderr, "getconf GNU_LIBC_VERSION: %v\n", err)
		return 1
	}
	v, err := check(rep, args[0])
	if err != nil {
		fmt.Fprintf(stderr, "glibcfloor: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "glibc %s <= floor %s\n", v, args[0])
	return 0
}

func main() { osExit(run(os.Args[1:])) }
