package seedlist

import (
	"os"
	"strings"
	"testing"
)

// pass1g is the recipes input of seed pass 1g: the 25 members, libcxx.llvm.org
// and go.dev.
const pass1g = "curl.se freedesktop.org/pkg-config gnu.org/autoconf gnu.org/automake gnu.org/bash gnu.org/binutils gnu.org/bison gnu.org/coreutils gnu.org/diffutils gnu.org/findutils gnu.org/gawk gnu.org/gcc/libstdcxx gnu.org/glibc gnu.org/grep gnu.org/gzip gnu.org/help2man gnu.org/libtool gnu.org/m4 gnu.org/make gnu.org/patch gnu.org/sed gnu.org/tar gnu.org/texinfo kernel.org/linux-headers llvm.org libcxx.llvm.org go.dev"

func fixtureMembers(t *testing.T) []string {
	t.Helper()
	src, err := os.ReadFile("testdata/base-toolchain.hcl")
	if err != nil {
		t.Fatal(err)
	}
	m, err := Members(src, ToolchainSet)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestMembersReadsTheSet(t *testing.T) {
	if got := len(fixtureMembers(t)); got != 25 {
		t.Fatalf("members = %d, want 25", got)
	}
}

func TestMembersRefusesAnEmptyOrUnreadableSet(t *testing.T) {
	for name, c := range map[string]struct{ src, say string }{
		"empty":     {"members = {}\n", "names no member"},
		"no member": {"x = 1\n", "names no member"},
		"garbage":   {"members = {{{", "was not read"},
	} {
		_, err := Members([]byte(c.src), "s")
		if err == nil || !strings.Contains(err.Error(), c.say) {
			t.Errorf("%s: err = %v, want it to say %q", name, err, c.say)
		}
	}
}

func TestUnionIsTheMembersTheAmbientProjectsAndGoDev(t *testing.T) {
	u := Union(fixtureMembers(t))
	if len(u) != 27 {
		t.Fatalf("union = %d projects, want 27: %v", len(u), u)
	}
	if got := Missing(pass1g, u); len(got) != 0 {
		t.Errorf("pass 1g omits %v", got)
	}
	if got := Missing(strings.Join(u, " "), strings.Fields(pass1g)); len(got) != 0 {
		t.Errorf("the union omits %v of pass 1g", got)
	}
}

func TestPass1zWithoutLibcxxIsMissingIt(t *testing.T) {
	pass1z := strings.Replace(pass1g, " libcxx.llvm.org", "", 1)
	got := Missing(pass1z, Union(fixtureMembers(t)))
	if len(got) != 1 || got[0] != "libcxx.llvm.org" {
		t.Fatalf("missing = %v, want [libcxx.llvm.org]", got)
	}
}

func TestMissingIgnoresAConstraint(t *testing.T) {
	if got := Missing("a@~1 b", []string{"a", "b", "c"}); len(got) != 1 || got[0] != "c" {
		t.Fatalf("missing = %v", got)
	}
}

func TestOrderFollowsOrderTxtThenTheRest(t *testing.T) {
	order, err := ReadOrder(strings.NewReader("# c\nb@~1\na # x\n\nc\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(order, " "); got != "b a c" {
		t.Fatalf("order = %q", got)
	}
	if got := strings.Join(InOrder([]string{"a", "z", "c", "b", "y"}, order), " "); got != "b a c y z" {
		t.Fatalf("in order = %q", got)
	}
}

func TestTheRealOrderListsEveryRequiredProjectButGoDev(t *testing.T) {
	f, err := os.Open("../seed/order.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	order, err := ReadOrder(f)
	if err != nil {
		t.Fatal(err)
	}
	listed := strings.Join(order, " ")
	for _, p := range Union(fixtureMembers(t)) {
		if p != "go.dev" && !strings.Contains(" "+listed+" ", " "+p+" ") {
			t.Errorf("seed/order.txt does not list %s", p)
		}
	}
}
