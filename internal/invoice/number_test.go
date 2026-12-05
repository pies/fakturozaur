package invoice

import (
	"testing"
	"time"
)

func TestGuessFormat(t *testing.T) {
	day := func(s string) time.Time { d, _ := time.Parse(time.DateOnly, s); return d }
	for _, c := range []struct {
		want    string
		numbers []string
		days    []time.Time
	}{
		{"{rrrr}/{mm}/{nr}", []string{"2026/12/12", "2026/11/1", "2026/11/2A"}, []time.Time{day("2026-12-03"), day("2026-11-30"), day("2026-11-30")}},
		{"{nr}/KOR/{mm}/{rrrr}", []string{"1/KOR/12/2026"}, []time.Time{day("2026-12-03")}},
		{"FV {nr}/{rrrr}", []string{"FV 12/2026", "FV 13/2026"}, []time.Time{day("2026-12-03"), day("2026-12-04")}},
		{"", []string{"001/2026", "A/7"}, []time.Time{day("2026-12-03"), day("2026-12-04")}},
		{"", nil, nil},
	} {
		if got := GuessFormat(c.numbers, c.days); got != c.want {
			t.Errorf("%v: %q, want %q", c.numbers, got, c.want)
		}
	}
}
