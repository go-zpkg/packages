package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestCheck(t *testing.T) {
	for _, c := range []struct {
		report, floor string
		want          string // "" = pass, else a substring of the error
	}{
		{"glibc 2.41\n", "2.41", ""},
		{"glibc 2.36\n", "2.41", ""},
		{"glibc 2.9\n", "2.41", ""},
		{"glibc 2.42\n", "2.41", "newer than the floor 2.41"},
		{"glibc 3.0\n", "2.41", "newer than the floor 2.41"},
		{"musl 1.2\n", "2.41", "not glibc"},
		{"glibc\n", "2.41", "not glibc"},
		{"glibc 2\n", "2.41", `version "2": want MAJOR.MINOR`},
		{"glibc x.y\n", "2.41", `version "x.y"`},
		{"glibc 2.y\n", "2.41", `version "2.y"`},
		{"glibc 2.41\n", "bad", `version "bad": want MAJOR.MINOR`},
		{"glibc 2.41\n", "x.1", `version "x.1"`},
		{"glibc 2.41\n", "2.z", `version "2.z"`},
	} {
		_, err := check(c.report, c.floor)
		switch {
		case c.want == "" && err != nil:
			t.Errorf("check(%q,%q) = %v, want pass", c.report, c.floor, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("check(%q,%q) err=%v, want it to contain %q", c.report, c.floor, err, c.want)
		}
	}
}

func TestRun(t *testing.T) {
	var out, errb bytes.Buffer
	stdout, stderr = &out, &errb
	getconf = func() (string, error) { return "glibc 2.41\n", nil }
	if rc := run([]string{"2.41"}); rc != 0 || out.String() != "glibc 2.41 <= floor 2.41\n" || errb.Len() != 0 {
		t.Fatalf("rc=%d out=%q err=%q", rc, out.String(), errb.String())
	}

	errb.Reset()
	if rc := run([]string{"2.40"}); rc != 1 || !strings.Contains(errb.String(), "newer than the floor 2.40") {
		t.Fatalf("newer glibc must fail: rc=%d err=%q", rc, errb.String())
	}

	errb.Reset()
	if rc := run(nil); rc != 1 || !strings.Contains(errb.String(), "usage: glibcfloor") {
		t.Fatalf("no args must fail with usage: rc=%d err=%q", rc, errb.String())
	}
	errb.Reset()
	if rc := run([]string{"2.41", "extra"}); rc != 1 || !strings.Contains(errb.String(), "usage: glibcfloor") {
		t.Fatalf("two args must fail with usage: rc=%d err=%q", rc, errb.String())
	}

	errb.Reset()
	getconf = func() (string, error) { return "", errors.New("boom") }
	if rc := run([]string{"2.41"}); rc != 1 || !strings.Contains(errb.String(), "GNU_LIBC_VERSION: boom") {
		t.Fatalf("getconf error must fail: rc=%d err=%q", rc, errb.String())
	}
}
