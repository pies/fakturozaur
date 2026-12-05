package office

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"sort"
	"time"

	"faktury/internal/prices"
	"faktury/internal/stats"
)

// history is what is kept of one currency's NBP rates: every working day from First to Last.
type history struct {
	First string            `json:"first"`
	Last  string            `json:"last"`
	Mid   map[string]string `json:"mid"`
	days  []string
}

// Statistics are the company's invoices in one currency. Rates that aren't kept yet come from
// NBP and are kept for the next time.
func (o *Office) Statistics(ctx context.Context, company int64, currency string) ([]stats.Entry, error) {
	invs, err := o.Invoices(company)
	if err != nil {
		return nil, err
	}
	currencies, first, last := stats.Needs(invs, currency)
	known := map[string]*history{}
	if first != "" {
		start, err := time.Parse(time.DateOnly, first)
		if err != nil {
			return nil, err
		}
		from := start.AddDate(0, 0, -14).Format(time.DateOnly) // a day without a table takes an earlier one
		for _, c := range currencies {
			if known[c], err = o.history(ctx, c, from, last); err != nil {
				return nil, err
			}
		}
	}
	return stats.Convert(invs, currency, func(c, day string) (*big.Rat, error) {
		h := known[c]
		if h == nil {
			return nil, fmt.Errorf("brak kursów %s", c)
		}
		i := sort.SearchStrings(h.days, day) // that day's, or the last one before
		if i == len(h.days) || h.days[i] != day {
			i--
		}
		if i < 0 {
			return nil, fmt.Errorf("NBP nie ma kursu %s z %s", c, day)
		}
		r, ok := new(big.Rat).SetString(h.Mid[h.days[i]])
		if !ok {
			return nil, fmt.Errorf("zły kurs %s z %s", c, h.days[i])
		}
		return r, nil
	})
}

// history has the rates of a currency at least from one day to another.
func (o *Office) history(ctx context.Context, currency, from, to string) (*history, error) {
	o.ratesMu.Lock()
	defer o.ratesMu.Unlock()
	name := "nbp-" + currency
	h := &history{Mid: map[string]string{}}
	if v, err := o.Setting(name); err != nil {
		return nil, err
	} else if v != "" {
		json.Unmarshal([]byte(v), h) // a broken one is fetched again
		if h.Mid == nil {
			h = &history{Mid: map[string]string{}}
		}
	}
	yesterday := o.Now().AddDate(0, 0, -1).Format(time.DateOnly)
	to = min(to, yesterday) // today's rate may not be there yet, and isn't needed
	var spans [][2]string
	if h.First == "" {
		spans = append(spans, [2]string{from, to})
	} else {
		if from < h.First {
			spans = append(spans, [2]string{from, day(h.First, -1)})
		}
		if to > h.Last {
			spans = append(spans, [2]string{day(h.Last, 1), to})
		}
	}
	changed := false
	for _, s := range spans {
		for start := s[0]; start <= s[1]; start = day(start, 360) {
			end := min(day(start, 359), s[1])
			got, err := o.rates(ctx, currency, start, end)
			if err != nil {
				return nil, err
			}
			for _, r := range got {
				h.Mid[r.Date] = r.Value
			}
			changed = true
		}
		if h.First == "" || s[0] < h.First {
			h.First = s[0]
		}
		if s[1] > h.Last {
			h.Last = s[1]
		}
	}
	if changed {
		b, err := json.Marshal(h)
		if err != nil {
			return nil, err
		}
		if err := o.SaveSetting(name, string(b)); err != nil {
			return nil, err
		}
	}
	for d := range h.Mid {
		h.days = append(h.days, d)
	}
	sort.Strings(h.days)
	return h, nil
}

func day(d string, n int) string {
	t, err := time.Parse(time.DateOnly, d)
	if err != nil {
		return d
	}
	return t.AddDate(0, 0, n).Format(time.DateOnly)
}

// ErrNoPrices means that there is no index of prices for a currency.
var ErrNoPrices = errors.New("brak danych o inflacji dla tej waluty")

// Prices is the index of prices for a currency's country, by month. It is kept, and asked for
// again after a week; if Eurostat doesn't answer then, the kept one does.
func (o *Office) Prices(ctx context.Context, currency string) (map[string]float64, error) {
	place, ok := prices.Places[currency]
	if !ok {
		return nil, ErrNoPrices
	}
	name := "hicp-" + place
	var kept struct {
		Asked string             `json:"asked"`
		Index map[string]float64 `json:"index"`
	}
	if v, err := o.Setting(name); err != nil {
		return nil, err
	} else if v != "" {
		json.Unmarshal([]byte(v), &kept) // a broken one is asked for again
	}
	today := o.Now().Format(time.DateOnly)
	if len(kept.Index) > 0 && kept.Asked > day(today, -7) {
		return kept.Index, nil
	}
	got, err := o.prices(ctx, place, "2000-01")
	if err != nil {
		if len(kept.Index) > 0 {
			return kept.Index, nil
		}
		return nil, err
	}
	kept.Asked, kept.Index = today, got
	b, err := json.Marshal(kept)
	if err != nil {
		return nil, err
	}
	return got, o.SaveSetting(name, string(b))
}
