package stats

import (
	"math"
	"math/big"
	"testing"
	"time"

	"faktury/internal/invoice"
)

func inv(day, currency, buyer string, net invoice.Amount, status invoice.Status) *invoice.Invoice {
	return &invoice.Invoice{Kind: invoice.Regular, Status: status, IssueDate: day, Currency: currency, Buyer: invoice.Client{Name: buyer},
		Lines: []invoice.Line{{Name: "Usługa", Quantity: "1", Price: net.String(), Rate: "np I"}}}
}

func near(a, b float64) bool { return math.Abs(a-b) < 0.005 }

func TestConvert(t *testing.T) {
	rates := func(currency, day string) (*big.Rat, error) {
		r := map[string]string{"GBP": "5", "EUR": "4"}[currency]
		if day >= "2026-06-01" && currency == "GBP" {
			r = "5.5"
		}
		x, _ := new(big.Rat).SetString(r)
		return x, nil
	}
	invs := []*invoice.Invoice{
		inv("2026-01-10", "GBP", "A", 10000, invoice.Imported), // 100 GBP = 500 PLN = 125 EUR
		inv("2026-06-10", "GBP", "A", 10000, invoice.Accepted), // 100 GBP = 550 PLN = 137,50 EUR
		inv("2026-03-01", "PLN", "B", 40000, invoice.Accepted), // 400 PLN = 100 EUR
		inv("2026-03-02", "PLN", "B", 99900, invoice.Draft),    // not counted
		inv("2025-03-05", "EUR", "B", 5000, invoice.Accepted),  // 50 EUR
	}
	k := inv("2026-03-03", "PLN", "B", 0, invoice.Imported)
	k.Archive = &invoice.Archive{Kind: "Faktura korygująca do 1", Net: -4000, Gross: -4000}
	invs = append(invs, k)                                        // -40 PLN = -10 EUR
	late := inv("2026-07-01", "PLN", "B", 8000, invoice.Accepted) // for June
	late.SaleDate = "2026-06-30"
	invs = append(invs, late) // 80 PLN = 20 EUR
	got, err := Convert(invs, "EUR", rates)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 6 || got[0].Day != "2025-03-05" {
		t.Fatalf("%+v", got)
	}
	now := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	ps := []Period{Pick(Months12, now, got, now), Pick(Year, now, got, now), {}, Pick(AllYears, now, got, now)}
	if ps[0].First != "2026-01" || ps[0].Last != "2026-12" || ps[0].Label != "sty 2026 – gru 2026" || ps[1].Label != "2026" || ps[3].Label != "2025–2026" || ps[3].First != "2025-01" {
		t.Fatalf("%+v", ps)
	}
	if p := Pick(Months12, time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC), got, now); p.First != "2025-06" || p.Last != "2026-05" {
		t.Errorf("%+v", p)
	}
	if first, last := Bounds(got, now); first.Format("2006-01") != "2025-03" || last.Format("2006-01") != "2026-12" {
		t.Error(first, last)
	}
	s := Sum(got, ps[1])
	if !near(s.Net, 125+137.5+100-10+20) || s.Invoices != 4 || s.Corrections != 1 || s.Clients != 2 {
		t.Errorf("%+v", s)
	}
	if b := Sum(got, ps[1].Before()); !near(b.Net, 50) {
		t.Errorf("before %+v", b)
	}
	bars := Bars(got, ps[1])
	if len(bars) != 12 || !near(bars[2].Net, 90) {
		t.Errorf("%+v", bars)
	}
	if !near(bars[5].Net, 157.5) || !near(bars[6].Net, 0) {
		t.Errorf("June %v, July %v", bars[5].Net, bars[6].Net)
	}
	ys := Years(got, ps[1], now)
	if len(ys) != 2 || ys[0].Label != "2025" || !ys[1].Current || !near(ys[0].Net[2], 50) || ys[0].Known[1] || !ys[0].Known[2] || ys[1].Known[11] || !ys[1].Known[10] {
		t.Errorf("%+v", ys)
	}
	if ys := Years(got, ps[0], now); len(ys) != 2 || ys[0].Label != "2025" || ys[1].Label != "2026" {
		t.Errorf("%+v", ys)
	}
	if ys := Years(got, Period{First: "2025-06", Last: "2026-05"}, now); len(ys) != 2 || ys[0].Label != "2024/25" || ys[1].Label != "2025/26" || !ys[1].Current {
		t.Errorf("%+v", ys)
	}
	if all := Bars(got, Period{First: "2020-01", Last: "2026-12"}); len(all) != 7 || all[6].Key != "2026" {
		t.Errorf("%+v", all)
	}
	c := Clients(got, ps[1], 5)
	if c[0].Name != "A" || !near(c[0].Net, 262.5) || c[1].Count != 2 {
		t.Errorf("%+v", c)
	}
	if c := Clients(got, ps[1], 1); len(c) != 1 || c[0].Name != "Pozostali klienci" {
		t.Errorf("%+v", c)
	}
	if p := Products(got, ps[1], 5); len(p) != 1 || !near(p[0].Net, 382.5) {
		t.Errorf("%+v", p)
	}
	if cur, first, last := Needs(invs, "USD"); len(cur) != 3 || first != "2025-03-05" || last != "2026-07-01" {
		t.Errorf("%v %s %s", cur, first, last)
	}
}

// A correction of the date of the sale moves the invoice to its month, and adds nothing.
func TestDateCorrection(t *testing.T) {
	original := inv("2026-07-01", "PLN", "A", 10000, invoice.Imported)
	original.Number, original.SaleDate = "2026/07/1", "2026-07-01"
	original.Archive = &invoice.Archive{Kind: "Faktura VAT", Net: 10000, Gross: 10000}
	k := inv("2026-07-02", "PLN", "A", 0, invoice.Imported)
	k.Number, k.SaleDate = "1/KOR/07/2026", "2026-06-30"
	k.Archive = &invoice.Archive{Kind: "Faktura korygująca do 2026/07/1 (Błąd rachunkowy lub inna oczywista omyłka)"}
	got, err := Convert([]*invoice.Invoice{original, k}, "PLN", nil)
	if err != nil {
		t.Fatal(err)
	}
	bars := Bars(got, Period{First: "2026-01", Last: "2026-12"})
	if !near(bars[5].Net, 100) || !near(bars[6].Net, 0) || bars[5].Count != 1 {
		t.Errorf("June %+v, July %+v", bars[5], bars[6])
	}
	if s := Sum(got, Period{First: "2026-01", Last: "2026-12"}); s.Invoices != 1 || s.Corrections != 1 || !near(s.Net, 100) {
		t.Errorf("%+v", s)
	}
}

func TestDeflate(t *testing.T) {
	in := []Entry{{Month: "2024-01", Net: 100, Lines: []Line{{"x", 100}}}, {Month: "2025-12", Net: 100}, {Month: "2026-02", Net: 100}}
	out, base := Deflate(in, map[string]float64{"2024-01": 100, "2025-12": 110})
	if base != "2025-12" || !near(out[0].Net, 110) || !near(out[0].Lines[0].Net, 110) || !near(out[1].Net, 100) || !near(out[2].Net, 100) || in[0].Lines[0].Net != 100 {
		t.Errorf("%s %+v", base, out)
	}
}
