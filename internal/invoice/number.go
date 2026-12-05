package invoice

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// The default formats of numbers.
const (
	DefaultFormat           = "FV/{nr}/{mm}/{rrrr}"
	DefaultCorrectionFormat = "KOR/{nr}/{mm}/{rrrr}"
)

// Format is the format of the numbers for a kind of document.
func (c *Company) Format(k Kind) string {
	if k == Correction {
		return c.CorrectionFormat
	}
	return c.NumberFormat
}

// CheckFormat says what is wrong with a format of numbers.
func CheckFormat(format string) error {
	if strings.Count(format, "{nr}") != 1 {
		return fmt.Errorf("format numeru musi zawierać raz {nr}")
	}
	if !strings.Contains(format, "{rrrr}") {
		return fmt.Errorf("format numeru musi zawierać {rrrr}, bo numery nie mogą się powtarzać między latami")
	}
	if rest := regexp.MustCompile(`\{(nr|mm|rrrr)\}`).ReplaceAllString(format, ""); strings.ContainsAny(rest, "{}") {
		return fmt.Errorf("format numeru zna tylko {nr}, {mm} i {rrrr}")
	}
	return nil
}

// GuessFormat is the format that most of these numbers have, or "". The numbers and days
// of issue go together.
func GuessFormat(numbers []string, days []time.Time) string {
	count, best := map[string]int{}, ""
	for i, n := range numbers {
		runs := regexp.MustCompile(`\d+`).FindAllStringIndex(n, -1)
		seen := map[string]bool{}
		// Each run of digits may be the counter, the year or the month. A number like
		// 12/12/2026 can be read in two ways; the others decide.
		for _, seq := range runs {
			for _, year := range runs {
				for _, month := range append(runs, nil) {
					f, last := "", 0
					for _, r := range runs {
						f += n[last:r[0]]
						switch {
						case r[0] == seq[0]:
							f += "{nr}"
						case r[0] == year[0]:
							f += "{rrrr}"
						case month != nil && r[0] == month[0]:
							f += "{mm}"
						default:
							f += n[r[0]:r[1]]
						}
						last = r[1]
					}
					f += n[last:]
					if seen[f] || CheckFormat(f) != nil {
						continue
					}
					seen[f] = true
					if s := ParseNumber(f, days[i], n); s > 0 && FormatNumber(f, days[i], s) == n {
						count[f]++
					}
				}
			}
		}
	}
	for f, n := range count {
		// A month left as it is fits only its own invoices, so the more general format wins a draw.
		if n > count[best] || n == count[best] && (strings.Count(f, "{") > strings.Count(best, "{") || strings.Count(f, "{") == strings.Count(best, "{") && f < best) {
			best = f
		}
	}
	if count[best]*2 <= len(numbers) {
		return ""
	}
	return best
}

func fill(format string, day time.Time) string {
	return strings.NewReplacer("{mm}", day.Format("01"), "{rrrr}", day.Format("2006")).Replace(format)
}

// FormatNumber is the number with this counter on this day.
func FormatNumber(format string, day time.Time, seq int) string {
	return strings.Replace(fill(format, day), "{nr}", strconv.Itoa(seq), 1)
}

// ParseNumber is the counter in a number of this day's period, or 0.
func ParseNumber(format string, day time.Time, number string) int {
	before, after, _ := strings.Cut(fill(format, day), "{nr}")
	s, ok := strings.CutPrefix(number, before)
	if !ok {
		return 0
	}
	if s, ok = strings.CutSuffix(s, after); !ok {
		return 0
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 {
		return 0
	}
	return n
}

// NextNumber follows the highest number used in this day's period.
func NextNumber(format string, day time.Time, used []string) string {
	top := 0
	for _, n := range used {
		top = max(top, ParseNumber(format, day, n))
	}
	return FormatNumber(format, day, top+1)
}

var months = []string{"styczeń", "luty", "marzec", "kwiecień", "maj", "czerwiec", "lipiec",
	"sierpień", "wrzesień", "październik", "listopad", "grudzień"}

// Make is a new draft from the template, with the month and year filled in.
func (t *Template) Make(day time.Time) *Invoice {
	inv := t.Invoice.Copy()
	inv.CompanyID = t.CompanyID
	r := strings.NewReplacer("{miesiąc}", months[day.Month()-1], "{mm}", day.Format("01"), "{rrrr}", day.Format("2006"))
	for i := range inv.Lines {
		inv.Lines[i].Name = r.Replace(inv.Lines[i].Name)
	}
	inv.Notes = r.Replace(inv.Notes)
	return inv
}

// Due says if the template should make this month's draft now.
func (t *Template) Due(now time.Time) bool {
	if t.Day == 0 || t.LastRun >= now.Format("2006-01") {
		return false
	}
	last := time.Date(now.Year(), now.Month()+1, 0, 0, 0, 0, 0, now.Location()).Day()
	return now.Day() >= min(t.Day, last)
}
