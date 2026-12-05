package invoice

import "testing"

func TestShortName(t *testing.T) {
	for name, want := range map[string]string{
		"Ninozaur Sp. z o.o.":                          "Ninozaur",
		"ACME SPÓŁKA Z OGRANICZONĄ ODPOWIEDZIALNOŚCIĄ": "ACME",
		"„Kot i Pies” S.A.":                            "Kot i Pies",
		"Firma Sapphire":                               "Firma Sapphire",
		"Jan Kowalski Usługi IT":                       "Jan Kowalski Usługi IT",
		"Abc Software sp.k.":                           "Abc Software",
		"Nowak, Wiśniewski s.c.":                       "Nowak, Wiśniewski",
	} {
		if got := (&Company{Name: name}).ShortName(); got != want {
			t.Errorf("%q: %q, want %q", name, got, want)
		}
	}
	if got := (&Company{Name: "X sp. z o.o.", Short: "Iks"}).ShortName(); got != "Iks" {
		t.Error(got)
	}
}
