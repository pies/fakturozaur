package nbp

import (
	"context"
	"os"
	"testing"
)

// NBP_LIVE=1 asks NBP itself.
func TestLive(t *testing.T) {
	if os.Getenv("NBP_LIVE") == "" {
		t.Skip("NBP_LIVE is not set")
	}
	r, err := Before(context.Background(), "EUR", "2025-01-02")
	if err != nil || r.Date != "2024-12-31" {
		t.Fatal(r, err)
	}
	all, err := Range(context.Background(), "GBP", "2025-01-01", "2025-12-31")
	if err != nil || len(all) < 240 {
		t.Fatal(len(all), err)
	}
	if none, err := Range(context.Background(), "GBP", "2025-12-25", "2025-12-26"); err != nil || len(none) != 0 {
		t.Fatal(none, err)
	}
}
