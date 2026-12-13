package main

import (
	"os"
	"strings"
	"testing"
)

// TestRecipeEntriesTable runs the shared table through Validate. pinpreflight
// reads the same file, so the two grammars agree on every row.
func TestRecipeEntriesTable(t *testing.T) {
	b, err := os.ReadFile("testdata/recipe-entries.txt")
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
		in := okTo(lanDest)
		in.Recipes = word
		_, err := Validate(in)
		switch verdict {
		case "ok":
			if err != nil {
				t.Errorf("%q refused: %v", word, err)
			}
		case "no":
			if err == nil {
				t.Errorf("%q admitted", word)
			}
		default:
			t.Fatalf("bad row %q", line)
		}
	}
	if rows < 10 {
		t.Fatalf("only %d rows read", rows)
	}
}
