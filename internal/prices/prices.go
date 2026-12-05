// Package prices reads Eurostat's monthly index of consumer prices (HICP), to tell how much
// money of one month is worth in another.
package prices

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

var host = "https://ec.europa.eu"

// Places are where the prices of a currency are measured. Eurostat has no recent ones for
// the pound and the dollar.
var Places = map[string]string{"PLN": "PL", "EUR": "EA", "CHF": "CH", "CZK": "CZ", "DKK": "DK", "SEK": "SE", "NOK": "NO"}

// Index is the index of prices of a place in every month since a month, such as 2014-01.
func Index(ctx context.Context, place, since string) (map[string]float64, error) {
	q := url.Values{"format": {"JSON"}, "lang": {"en"}, "geo": {place}, "coicop": {"CP00"}, "unit": {"I15"}, "sinceTimePeriod": {since}}
	req, err := http.NewRequestWithContext(ctx, "GET", host+"/eurostat/api/dissemination/statistics/1.0/data/prc_hicp_midx?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Fakturozaur")
	req.Header.Set("Accept", "application/json")
	client := http.Client{Timeout: 60 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("brak połączenia z Eurostatem: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Eurostat nie dał wskaźnika cen (błąd %d)", resp.StatusCode)
	}
	var d struct {
		Value     map[string]float64
		Dimension struct {
			Time struct {
				Category struct {
					Index map[string]int
				}
			}
		}
	}
	if err := json.NewDecoder(resp.Body).Decode(&d); err != nil {
		return nil, fmt.Errorf("niezrozumiała odpowiedź Eurostatu: %w", err)
	}
	out := map[string]float64{}
	for month, i := range d.Dimension.Time.Category.Index { // one place: the time is the whole index
		if v, ok := d.Value[strconv.Itoa(i)]; ok && v > 0 {
			out[month] = v
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("Eurostat nie ma wskaźnika cen dla %s", place)
	}
	return out, nil
}
