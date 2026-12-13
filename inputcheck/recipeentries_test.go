package main

import (
	"os"
	"strings"
	"testing"
)

// tableRows is the exact row count of testdata/recipe-entries.txt.
const tableRows = 24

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
	if rows != tableRows {
		t.Fatalf("%d rows read, the table has %d: truncated or edited without this count", rows, tableRows)
	}
}

// TestSeedOrderWordsAreAdmitted feeds every word of seed/order.txt, which
// dispatch-seed.sh sends as `recipes`, through Validate.
func TestSeedOrderWordsAreAdmitted(t *testing.T) {
	b, err := os.ReadFile("../seed/order.txt")
	if err != nil {
		t.Fatal(err)
	}
	words := 0
	for _, line := range strings.Split(string(b), "\n") {
		line, _, _ = strings.Cut(line, "#")
		for _, w := range strings.Fields(line) {
			words++
			in := okTo(lanDest)
			in.Recipes = w
			if _, err := Validate(in); err != nil {
				t.Errorf("seed/order.txt word %q refused: %v", w, err)
			}
		}
	}
	if words < 90 {
		t.Fatalf("only %d words read from seed/order.txt", words)
	}
}
