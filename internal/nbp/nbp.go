// Package nbp reads exchange rates of the National Bank of Poland (table A).
package nbp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

var host = "https://api.nbp.pl"

const userAgent = "Fakturozaur"

// Rate is the price of one unit in PLN.
type Rate struct {
	Value string
	Date  string
	Table string
}

// Before is the rate of the last working day before a day.
func Before(ctx context.Context, currency, day string) (*Rate, error) {
	d, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return nil, err
	}
	url := fmt.Sprintf("%s/api/exchangerates/rates/a/%s/%s/%s/?format=json", host, strings.ToLower(currency),
		d.AddDate(0, 0, -14).Format(time.DateOnly), d.AddDate(0, 0, -1).Format(time.DateOnly))
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent) // NBP refuses Go's own
	req.Header.Set("Accept", "application/json")
	client := http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("brak połączenia z NBP: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("NBP nie ma kursu %s sprzed %s (błąd %d)", currency, day, resp.StatusCode)
	}
	var a struct {
		Rates []struct {
			No            string
			EffectiveDate string
			Mid           json.Number
		}
	}
	if err := json.NewDecoder(resp.Body).Decode(&a); err != nil || len(a.Rates) == 0 {
		return nil, fmt.Errorf("niezrozumiała odpowiedź NBP: %v", err)
	}
	r := a.Rates[len(a.Rates)-1]
	return &Rate{Value: r.Mid.String(), Date: r.EffectiveDate, Table: r.No}, nil
}

// Range is every rate of table A from one day to another, at most 367 days apart.
// A range with no working day has no rates and no error.
func Range(ctx context.Context, currency, from, to string) ([]Rate, error) {
	url := fmt.Sprintf("%s/api/exchangerates/rates/a/%s/%s/%s/?format=json", host, strings.ToLower(currency), from, to)
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent) // NBP refuses Go's own
	req.Header.Set("Accept", "application/json")
	client := http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("brak połączenia z NBP: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("NBP nie dał kursów %s od %s do %s (błąd %d)", currency, from, to, resp.StatusCode)
	}
	var a struct {
		Rates []struct {
			No            string
			EffectiveDate string
			Mid           json.Number
		}
	}
	if err := json.NewDecoder(resp.Body).Decode(&a); err != nil {
		return nil, fmt.Errorf("niezrozumiała odpowiedź NBP: %w", err)
	}
	var out []Rate
	for _, r := range a.Rates {
		out = append(out, Rate{Value: r.Mid.String(), Date: r.EffectiveDate, Table: r.No})
	}
	return out, nil
}
