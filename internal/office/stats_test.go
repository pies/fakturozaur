package office

import (
	"context"
	"math"
	"testing"
	"time"

	"faktury/internal/invoice"
	"faktury/internal/nbp"
)

func TestStatistics(t *testing.T) {
	o, _, draft := setup(t)
	var asked [][2]string
	o.rates = func(_ context.Context, currency, from, to string) ([]nbp.Rate, error) {
		asked = append(asked, [2]string{currency + " " + from, to})
		var out []nbp.Rate
		f, _ := time.Parse(time.DateOnly, from)
		e, _ := time.Parse(time.DateOnly, to)
		for d := f; !d.After(e); d = d.AddDate(0, 0, 1) {
			if d.Weekday() != time.Saturday && d.Weekday() != time.Sunday {
				out = append(out, nbp.Rate{Value: map[string]string{"GBP": "5", "EUR": "4"}[currency], Date: d.Format(time.DateOnly)})
			}
		}
		return out, nil
	}
	add := func(day, currency string, net invoice.Amount) {
		i := &invoice.Invoice{CompanyID: draft.CompanyID, Status: invoice.Imported, Kind: invoice.Regular, Number: day, IssueDate: day,
			Currency: currency, Buyer: invoice.Client{Name: "K"}, Archive: &invoice.Archive{Net: net, Gross: net}}
		if err := o.SaveImported(i); err != nil {
			t.Fatal(err)
		}
	}
	add("2024-03-02", "GBP", 10000) // Saturday: Friday's rate
	add("2026-11-30", "PLN", 40000)
	ctx := context.Background()
	got, err := o.Statistics(ctx, draft.CompanyID, "EUR")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || math.Abs(got[0].Net-125) > 0.001 || math.Abs(got[1].Net-100) > 0.001 {
		t.Fatalf("%+v", got)
	}
	// 2024-02-17 to 2026-11-30 in parts of 360 days, for both currencies
	if len(asked) != 6 || asked[3] != [2]string{"GBP 2024-02-17", "2025-02-10"} {
		t.Errorf("%v", asked)
	}
	asked = nil
	if _, err := o.Statistics(ctx, draft.CompanyID, "GBP"); err != nil || len(asked) != 0 {
		t.Errorf("asked again: %v %v", asked, err)
	}
	add("2023-01-02", "GBP", 100)
	if _, err := o.Statistics(ctx, draft.CompanyID, "PLN"); err != nil || len(asked) != 2 || asked[1][1] != "2024-02-16" {
		t.Errorf("only the missing part: %v %v", asked, err)
	}
}

func TestPrices(t *testing.T) {
	o, _, _ := setup(t)
	asked := 0
	fail := false
	o.prices = func(_ context.Context, place, since string) (map[string]float64, error) {
		asked++
		if fail {
			return nil, context.DeadlineExceeded
		}
		return map[string]float64{"2025-12": 110, "2024-01": 100}, nil
	}
	ctx := context.Background()
	if _, err := o.Prices(ctx, "GBP"); err != ErrNoPrices {
		t.Error(err)
	}
	if p, err := o.Prices(ctx, "PLN"); err != nil || p["2025-12"] != 110 || asked != 1 {
		t.Error(p, err, asked)
	}
	if _, err := o.Prices(ctx, "PLN"); err != nil || asked != 1 {
		t.Error("asked again within a week", err, asked)
	}
	o.Now = func() time.Time { return time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC) }
	fail = true
	if p, err := o.Prices(ctx, "PLN"); err != nil || p["2024-01"] != 100 || asked != 2 {
		t.Error("the kept one when Eurostat fails", p, err, asked)
	}
}
