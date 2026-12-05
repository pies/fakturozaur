package ui

import (
	"slices"
	"strings"
	"testing"
)

func TestMatches(t *testing.T) {
	for _, c := range []struct {
		text, search string
		want         bool
	}{
		{"Usługa programistyczna", "", true},
		{"Usługa programistyczna", "prog USLUGA", true},
		{"Usługa programistyczna", "usłu", true},
		{"Usługa programistyczna", "usługa serwis", false},
	} {
		if got := matches(c.text, c.search); got != c.want {
			t.Errorf("%q in %q: %v", c.search, c.text, got)
		}
	}
}

func TestOrder(t *testing.T) {
	names := []string{"Żaba", "zupa", "Ćma", "cebula", "Ala", "ąbc", "Adam"}
	slices.SortFunc(names, alphabetically)
	if got := strings.Join(names, " "); got != "Adam Ala ąbc cebula Ćma zupa Żaba" {
		t.Error(got)
	}
	for n, want := range map[int]string{1: "1 produkt", 2: "2 produkty", 5: "5 produktów", 12: "12 produktów", 22: "22 produkty", 25: "25 produktów"} {
		if got := productCount(n); got != want {
			t.Error(got)
		}
	}
}
