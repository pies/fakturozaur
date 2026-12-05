// Package stats sums up the invoices of a company in one currency.
package stats

import (
	"fmt"
	"math/big"
	"slices"
	"sort"
	"strings"
	"time"

	"faktury/internal/invoice"
)

// Rates gives the price of a currency in PLN on a day: of NBP's table of that day, or the last one before.
type Rates func(currency, day string) (*big.Rat, error)

// Entry is an invoice, in the chosen currency.
type Entry struct {
	Day        string // of issue
	Month      string // of the sale, which may be the month before the issue: 2026-12
	Client     string // the name
	ClientKey  string
	Currency   string // the invoice's own
	Correction bool
	Net        float64
	VAT        float64
	Gross      float64
	Lines      []Line // of an invoice that isn't a correction
}

// Line is what one line of an invoice brought, in the chosen currency.
type Line struct {
	Name string
	Net  float64
}

// Counts says if the invoice is a part of the statistics: sent, or brought from elsewhere.
func Counts(inv *invoice.Invoice) bool {
	return (inv.Status == invoice.Accepted || inv.Status == invoice.Imported) && inv.IssueDate != ""
}

// Needs are the currencies and the days that converting the invoices takes.
func Needs(invs []*invoice.Invoice, to string) (currencies []string, first, last string) {
	for _, inv := range invs {
		if !Counts(inv) {
			continue
		}
		day := inv.IssueDate
		for _, c := range []string{inv.Currency, to} {
			if c != "PLN" && !slices.Contains(currencies, c) {
				currencies = append(currencies, c)
			}
		}
		if first == "" || day < first {
			first = day
		}
		if day > last {
			last = day
		}
	}
	return
}

// Convert turns the invoices into entries in one currency, at NBP's rates of the day of issue:
// from the invoice's currency to PLN, and from PLN to the chosen one.
func Convert(invs []*invoice.Invoice, to string, rates Rates) ([]Entry, error) {
	var out []Entry
	one := big.NewRat(1, 1)
	pln := func(currency, day string) (*big.Rat, error) {
		if currency == "PLN" {
			return one, nil
		}
		return rates(currency, day)
	}
	// A correction may change the date of the sale. Then the invoice it corrects belongs to
	// the month of the corrected date; the latest correction wins.
	moved := map[string]string{}
	issued := map[string]string{}
	for _, inv := range invs {
		if target := corrects(inv); Counts(inv) && target != "" && inv.SaleDate != "" && inv.IssueDate >= issued[target] {
			moved[target], issued[target] = inv.SaleDate, inv.IssueDate
		}
	}
	for _, inv := range invs {
		if !Counts(inv) {
			continue
		}
		day := inv.IssueDate
		from, err := pln(inv.Currency, day)
		if err != nil {
			return nil, err
		}
		target, err := pln(to, day)
		if err != nil {
			return nil, err
		}
		if target.Sign() == 0 {
			return nil, fmt.Errorf("kurs %s z %s to zero", to, day)
		}
		factor := new(big.Rat).Quo(from, target)
		money := func(a invoice.Amount) float64 {
			f, _ := new(big.Rat).Mul(big.NewRat(int64(a), 100), factor).Float64()
			return f
		}
		t := inv.Totals()
		sold := inv.IssueDate
		if len(inv.SaleDate) >= 7 {
			sold = inv.SaleDate
		}
		if d := moved[inv.Number]; len(d) >= 7 && !isCorrection(inv) {
			sold = d
		}
		e := Entry{Day: inv.IssueDate, Month: sold[:min(7, len(sold))], Client: strings.TrimSpace(inv.Buyer.Name),
			Currency: inv.Currency, Correction: isCorrection(inv),
			Net: money(t.Net), VAT: money(t.VAT), Gross: money(t.Gross)}
		e.ClientKey = inv.Buyer.TaxID
		if e.ClientKey == "" {
			e.ClientKey = strings.ToLower(e.Client)
		}
		if !e.Correction {
			for _, l := range inv.Lines {
				e.Lines = append(e.Lines, Line{Name: strings.TrimSpace(l.Name), Net: money(l.Net())})
			}
		}
		out = append(out, e)
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].Month < out[j].Month || out[i].Month == out[j].Month && out[i].Day < out[j].Day
	})
	return out, nil
}

// corrects is the number of the invoice that a correction corrects, or empty.
func corrects(inv *invoice.Invoice) string {
	if inv.Corrected != nil {
		return inv.Corrected.Number
	}
	if !isCorrection(inv) || inv.Archive == nil {
		return ""
	}
	_, after, found := strings.Cut(inv.Archive.Kind, " do ") // "Faktura korygująca do 2026/07/1 (powód)"
	if !found {
		return ""
	}
	number, _, _ := strings.Cut(after, " (")
	return strings.TrimSpace(number)
}

func isCorrection(inv *invoice.Invoice) bool {
	if a := inv.Archive; a != nil && (strings.HasPrefix(a.Kind, "Faktura korygująca") || strings.HasPrefix(a.Kind, "Korekta")) {
		return true
	}
	return inv.Corrected != nil || inv.Kind == invoice.Correction
}

// Period is a span of whole months, from the first to the last one.
type Period struct {
	Label       string
	Kind        string // Months12, Year or AllYears
	First, Last string // 2026-01
}

// What one can look at.
const (
	Months12 = "12"   // 12 months to a month
	Year     = "year" // a calendar year
	AllYears = "all"  // everything
)

// Pick is the period of a kind that ends in a month (of a year, any month of it).
func Pick(kind string, end time.Time, entries []Entry, now time.Time) Period {
	switch kind {
	case Year:
		y := end.Year()
		return Period{fmt.Sprint(y), Year, fmt.Sprintf("%d-01", y), fmt.Sprintf("%d-12", y)}
	case AllYears:
		first := now.Year()
		if len(entries) > 0 {
			first = mustYear(entries[0].Month)
		}
		return Period{fmt.Sprintf("%d–%d", first, now.Year()), AllYears, fmt.Sprintf("%d-01", first), fmt.Sprintf("%d-12", now.Year())}
	}
	from := end.AddDate(0, -11, 0)
	return Period{monthYear(from) + " – " + monthYear(end), Months12, from.Format("2006-01"), end.Format("2006-01")}
}

// Bounds are the first and the last month one can go to: of the first invoice, and now.
func Bounds(entries []Entry, now time.Time) (first, last time.Time) {
	last = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	first = last
	if len(entries) > 0 {
		first, _ = time.Parse("2006-01", entries[0].Month)
	}
	return
}

var shortMonths = []string{"sty", "lut", "mar", "kwi", "maj", "cze", "lip", "sie", "wrz", "paź", "lis", "gru"}

func monthYear(t time.Time) string { return fmt.Sprintf("%s %d", shortMonths[t.Month()-1], t.Year()) }

// Months are the months of the period, in order.
func (p Period) Months() []string {
	var out []string
	t, err := time.Parse("2006-01", p.First)
	if err != nil {
		return nil
	}
	for m := t.Format("2006-01"); m <= p.Last; m = t.Format("2006-01") {
		out = append(out, m)
		t = t.AddDate(0, 1, 0)
	}
	return out
}

// Before is the period of the same length just before this one.
func (p Period) Before() Period {
	n := len(p.Months())
	first, _ := time.Parse("2006-01", p.First)
	return Period{Kind: p.Kind, First: first.AddDate(0, -n, 0).Format("2006-01"), Last: first.AddDate(0, -1, 0).Format("2006-01")}
}

func (p Period) has(month string) bool { return month >= p.First && month <= p.Last }

// Summary is the sum of a period.
type Summary struct {
	Net, VAT, Gross float64
	Invoices        int // without corrections
	Corrections     int
	Clients         int
	Months          int
}

// Sum adds up the entries of a period.
func Sum(entries []Entry, p Period) Summary {
	var s Summary
	clients := map[string]bool{}
	for _, e := range entries {
		if !p.has(e.Month) {
			continue
		}
		s.Net += e.Net
		s.VAT += e.VAT
		s.Gross += e.Gross
		if e.Correction {
			s.Corrections++
		} else {
			s.Invoices++
			clients[e.ClientKey] = true
		}
	}
	s.Clients = len(clients)
	s.Months = len(p.Months())
	return s
}

// Bar is the net sum of a month or a year.
type Bar struct {
	Key   string // 2026-03, or 2026 for a year
	Net   float64
	Count int
}

// Bars are the months of the period; of a long one, its years.
func Bars(entries []Entry, p Period) []Bar {
	months := p.Months()
	years := p.Kind == AllYears || len(months) > 24
	var out []Bar
	at := map[string]int{}
	for _, m := range months {
		key := m
		if years {
			key = m[:4]
		}
		if _, ok := at[key]; !ok {
			at[key] = len(out)
			out = append(out, Bar{Key: key})
		}
	}
	for _, e := range entries {
		key := e.Month
		if years {
			key = e.Month[:4]
		}
		if i, ok := at[key]; ok && p.has(e.Month) {
			out[i].Net += e.Net
			if !e.Correction {
				out[i].Count++
			}
		}
	}
	return out
}

// Series are the months of a period in one year: the chosen one, or the same months
// of another year.
type Series struct {
	Label   string // 2026, or 2025/26 for months over two years
	Year    int    // of the last month
	Current bool   // the chosen period
	Net     []float64
	Count   []int  // invoices, without corrections
	Known   []bool // false before the first invoice, after this month, and for this month without invoices
}

// Years are the period and the same months of every other year with invoices, the oldest
// first. They are for a period of at most 12 months.
func Years(entries []Entry, p Period, now time.Time) []Series {
	months := p.Months()
	if len(months) == 0 || len(entries) == 0 {
		return nil
	}
	first, last := entries[0].Month, now.Format("2006-01")
	end, _ := time.Parse("2006-01", p.Last)
	sum := map[string]float64{}
	invoiced := map[string]bool{} // months with invoices
	count := map[string]int{}
	for _, e := range entries {
		sum[e.Month] += e.Net
		invoiced[e.Month] = true
		if !e.Correction {
			count[e.Month]++
		}
	}
	start, _ := time.Parse("2006-01", p.First)
	var out []Series
	for shift := start.Year() - mustYear(first) + 1; shift >= mustYear(p.Last)-mustYear(last); shift-- {
		s := Series{Year: end.Year() - shift, Current: shift == 0}
		from, to := start.AddDate(-shift, 0, 0), end.AddDate(-shift, 0, 0)
		s.Label = fmt.Sprint(to.Year())
		if from.Year() != to.Year() {
			s.Label = fmt.Sprintf("%d/%02d", from.Year(), to.Year()%100)
		}
		any := false
		for i := range months {
			m := from.AddDate(0, i, 0).Format("2006-01")
			known := m >= first && (m < last || m == last && invoiced[m]) // this month once it has invoices
			s.Net = append(s.Net, sum[m])
			s.Count = append(s.Count, count[m])
			s.Known = append(s.Known, known)
			any = any || known
		}
		if any {
			out = append(out, s)
		}
	}
	return out
}

func mustYear(month string) int {
	t, _ := time.Parse("2006-01", month)
	return t.Year()
}

// Deflate gives the entries in the prices of the last month of an index of prices (by month,
// such as 2025-12). Months after it stay as they are; before it, they grow with the prices.
func Deflate(entries []Entry, index map[string]float64) (out []Entry, base string) {
	for m := range index {
		base = max(base, m)
	}
	out = make([]Entry, len(entries))
	for i, e := range entries {
		f := 1.0
		if v := index[e.Month]; v > 0 && e.Month < base {
			f = index[base] / v
		}
		e.Net, e.VAT, e.Gross = e.Net*f, e.VAT*f, e.Gross*f
		e.Lines = slices.Clone(e.Lines)
		for j := range e.Lines {
			e.Lines[j].Net *= f
		}
		out[i] = e
	}
	return out, base
}

// Share is a part of the sum, such as one client's.
type Share struct {
	Name  string
	Net   float64
	Count int
}

// Top are the biggest parts, at most n, and the rest together as "Pozostali".
func top(parts map[string]*Share, n int, rest string) []Share {
	var all []Share
	for _, s := range parts {
		all = append(all, *s)
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].Net != all[j].Net {
			return all[i].Net > all[j].Net
		}
		return all[i].Name < all[j].Name
	})
	if len(all) > n {
		other := Share{Name: rest}
		for _, s := range all[n-1:] {
			other.Net += s.Net
			other.Count += s.Count
		}
		all = append(all[:n-1], other)
	}
	return all
}

// Clients are the biggest buyers of the period.
func Clients(entries []Entry, p Period, n int) []Share {
	parts := map[string]*Share{}
	for _, e := range entries {
		if !p.has(e.Month) {
			continue
		}
		s := parts[e.ClientKey]
		if s == nil {
			s = &Share{Name: e.Client}
			parts[e.ClientKey] = s
		}
		s.Net += e.Net
		if !e.Correction {
			s.Count++
		}
	}
	return top(parts, n, "Pozostali klienci")
}

// Products are what sold best in the period, by the names on the invoices.
func Products(entries []Entry, p Period, n int) []Share {
	parts := map[string]*Share{}
	for _, e := range entries {
		if !p.has(e.Month) {
			continue
		}
		for _, l := range e.Lines {
			key := strings.ToLower(l.Name)
			s := parts[key]
			if s == nil {
				s = &Share{Name: l.Name}
				parts[key] = s
			}
			s.Net += l.Net
			s.Count++
		}
	}
	return top(parts, n, "Pozostałe")
}

// Currencies are the currencies the invoices of the period were in.
func Currencies(entries []Entry, p Period) []Share {
	parts := map[string]*Share{}
	for _, e := range entries {
		if !p.has(e.Month) {
			continue
		}
		s := parts[e.Currency]
		if s == nil {
			s = &Share{Name: e.Currency}
			parts[e.Currency] = s
		}
		s.Net += e.Net
		if !e.Correction {
			s.Count++
		}
	}
	return top(parts, 20, "Inne")
}
