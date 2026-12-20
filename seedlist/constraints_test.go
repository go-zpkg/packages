package seedlist

import (
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/go-zpkg/packages/builder"
)

// The two lists are read live: gawk comes from zpkb, linux-headers from
// builder/toolchain.txt.
func TestToolchainConstraintsReadsBothLists(t *testing.T) {
	cons, err := ToolchainConstraints()
	if err != nil {
		t.Fatal(err)
	}
	for p, by := range map[string]string{
		"gnu.org/gawk":             "zpkb's base toolchain",
		"kernel.org/linux-headers": "builder/toolchain.txt",
	} {
		if c := cons[p]; c.AskedBy != by || c.Want == "" {
			t.Errorf("%s: got %+v, want a constraint asked by %s", p, c, by)
		}
	}
	if c, ok := cons["gnu.org/m4"]; ok {
		t.Errorf("gnu.org/m4 is not constrained, got %+v", c)
	}
}

// A list that names nothing would constrain less and agree with more.
func TestToolchainConstraintsRefusesAnEmptyBuilderList(t *testing.T) {
	old := builder.Toolchain
	t.Cleanup(func() { builder.Toolchain = old })
	builder.Toolchain = "# nothing\n"
	cons, err := ToolchainConstraints()
	if err == nil || !strings.Contains(err.Error(), "builder/toolchain.txt names no package") || cons != nil {
		t.Errorf("got %v, %v", cons, err)
	}
}

// builder/toolchain.txt is mostly comment: entries carry a trailing `# why`,
// and several explanations run over lines of their own. A parser that took a
// comment line for a package would demand a pin on `#`.
func TestParseBuilderToolchainIgnoresComments(t *testing.T) {
	const in = `# the build toolchain, artifacts only

llvm.org                    # clang, lld, compiler-rt
kernel.org/linux-headers@~7.2
                            # PINNED so every architecture stages the SAME
                            # headers.
gnu.org/tar
`
	got, err := ParseBuilderToolchain(strings.NewReader(in), "toolchain.txt")
	if err != nil {
		t.Fatal(err)
	}
	// pkgspec form: the `@` comes off, because zpkb's list writes it that way
	// and the comparison has to see one shape.
	if want := []string{"llvm.org", "kernel.org/linux-headers~7.2", "gnu.org/tar"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// All comment and no package: an empty toolchain agrees with every order.
func TestParseBuilderToolchainRefusesAnEmptyList(t *testing.T) {
	_, err := ParseBuilderToolchain(strings.NewReader("# nothing here\n\n"), "toolchain.txt")
	if err == nil || !strings.Contains(err.Error(), "names no package") {
		t.Errorf("err = %v, want a refusal naming the empty list", err)
	}
}

// A read that fails mid-file must not be read as a shorter toolchain.
func TestParseBuilderToolchainSurfacesAReadFailure(t *testing.T) {
	_, err := ParseBuilderToolchain(iotest.TimeoutReader(strings.NewReader("llvm.org\ngnu.org/tar\n")), "toolchain.txt")
	if !errors.Is(err, iotest.ErrTimeout) {
		t.Errorf("err = %v, want the read failure", err)
	}
}

func TestMergeConstraints(t *testing.T) {
	got, err := MergeConstraints([]Source{{"one", []string{"a.org~1", "b.org"}}, {"two", []string{"a.org~1", "c.org^2"}}})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]Constraint{"a.org": {"~1", "one"}, "c.org": {"^2", "two"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}

	_, err = MergeConstraints([]Source{{"one", []string{"a.org~1"}}, {"two", []string{"a.org~2"}}})
	if err == nil || !strings.Contains(err.Error(), `one asks for "a.org~1", two asks for "a.org~2"`) {
		t.Errorf("two different constraints: err = %v", err)
	}

	_, err = MergeConstraints([]Source{{"one", []string{"~1"}}})
	if err == nil || !strings.HasPrefix(err.Error(), "one: ") {
		t.Errorf("an entry with no project: err = %v", err)
	}
}

func TestViolations(t *testing.T) {
	cons := map[string]Constraint{"gnu.org/gawk": {"~5.3", "zpkb"}}
	for entry, ok := range map[string]bool{
		"gnu.org/gawk@~5.3":    true,
		"gnu.org/gawk@=5.3.2":  true,
		"gnu.org/make":         true,
		"gnu.org/make@=4.4":    true,
		"gnu.org/gawkextra":    true,
		"gnu.org/gawk":         false,
		"gnu.org/gawk@":        false,
		"gnu.org/gawk@=":       false,
		"gnu.org/gawk@=5.4.1":  false,
		"gnu.org/gawk@=junk":   false,
		"gnu.org/gawk@5.3.2":   false, // the caret form: it builds 5.4.x
		"gnu.org/gawk@^5.3":    false,
		"gnu.org/gawk@~5.4":    false,
		"gnu.org/gawk@>=5.3.2": false,
	} {
		got := Violations(entry, cons)
		if (len(got) == 0) != ok {
			t.Errorf("%s: accepted = %v, want %v (%v)", entry, len(got) == 0, ok, got)
		}
		if !ok && len(got) == 1 && got[0] != entry+`: zpkb asks for "gnu.org/gawk~5.3", write gnu.org/gawk@~5.3` {
			t.Errorf("%s: message %q", entry, got[0])
		}
	}
	// Every entry is judged: a good one does not hide a bare duplicate.
	if got := Violations("gnu.org/gawk@~5.3\n gnu.org/gawk gnu.org/gawk@^5", cons); len(got) != 2 {
		t.Errorf("got %v, want the two bad entries", got)
	}
}

func TestSpell(t *testing.T) {
	got := Spell([]string{"a.org", "b.org"}, map[string]Constraint{"b.org": {"~2", "x"}, "z.org": {"~1", "x"}})
	if want := []string{"a.org", "b.org@~2"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// The list a dispatch is typed from honours the constraints.
func TestPass1RecipesFileIsSpelledWithItsConstraints(t *testing.T) {
	cons, err := ToolchainConstraints()
	if err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile("../seed/pass1-recipes.txt")
	if err != nil {
		t.Fatal(err)
	}
	var words []string
	named := map[string]bool{}
	for _, line := range strings.Split(string(src), "\n") {
		line, _, _ = strings.Cut(line, "#")
		for _, w := range strings.Fields(line) {
			words = append(words, w)
			name, _, _ := strings.Cut(w, "@")
			named[name] = true
		}
	}
	if !named["gnu.org/gawk"] || !named["kernel.org/linux-headers"] {
		t.Fatalf("the file names neither constrained project: %v", words)
	}
	if got := Violations(strings.Join(words, " "), cons); len(got) != 0 {
		t.Errorf("seed/pass1-recipes.txt: %v", got)
	}
}
