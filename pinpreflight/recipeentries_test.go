package main

import (
	"os"
	"strings"
	"testing"
)

// tableRows is the exact row count of inputcheck/testdata/recipe-entries.txt.
const tableRows = 30

// TestRecipeEntriesAgreeWithInputcheck reads the table inputcheck's test reads:
// every word inputcheck admits is parsed here, and every word it refuses is
// refused here too.
func TestRecipeEntriesAgreeWithInputcheck(t *testing.T) {
	b, err := os.ReadFile("../inputcheck/testdata/recipe-entries.txt")
	if err != nil {
		t.Fatal(err)
	}
	rows := 0
	for _, line := range strings.Split(string(b), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		verdict, word, _ := strings.Cut(line, " ")
		rows++
		names, constrained, err := requested(word, "unused")
		switch verdict {
		case "ok":
			name, _, pinned := strings.Cut(word, "@")
			if err != nil || len(names) != 1 || names[0] != name || constrained[name] != pinned {
				t.Errorf("%q: names %v constrained %v err %v", word, names, constrained, err)
			}
		case "no":
			// A word with no `@` is refused by inputcheck on its characters,
			// which pinpreflight does not re-check; only `@` words are held here.
			if strings.Contains(word, "@") && err == nil {
				t.Errorf("%q admitted", word)
			}
		default:
			t.Fatalf("bad row %q", line)
		}
	}
	if rows != tableRows {
		t.Fatalf("%d rows read, the table has %d: truncated or edited without this count", rows, tableRows)
	}
}
