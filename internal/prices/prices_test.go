package prices

import (
	"context"
	"os"
	"testing"
)

// PRICES_LIVE=1 asks Eurostat itself.
func TestLive(t *testing.T) {
	if os.Getenv("PRICES_LIVE") == "" {
		t.Skip("PRICES_LIVE is not set")
	}
	for _, place := range Places {
		got, err := Index(context.Background(), place, "2014-01")
		if err != nil || got["2014-01"] <= 0 || got["2024-12"] <= got["2014-01"] {
			t.Errorf("%s: %v %v", place, err, len(got))
		}
	}
}
