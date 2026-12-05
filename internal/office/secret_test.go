package office

import (
	"errors"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"
)

func TestSecret(t *testing.T) {
	keyring.MockInit()
	defer func(n int) { secretLimit = n }(secretLimit)
	long, other := strings.Repeat("abcdefg", 1000), strings.Repeat("x", 4001)
	for _, limit := range []int{0, 2000} {
		secretLimit = limit
		var old []string
		for _, want := range []string{"short", long, other, "short"} {
			if err := writeSecret("1", want); err != nil {
				t.Fatal(err)
			}
			if got, err := readSecret("1"); err != nil || got != want {
				t.Fatalf("limit %d: %d of %d bytes, %v", limit, len(got), len(want), err)
			}
			for _, n := range old {
				if _, err := keyring.Get(keyringService, n); !errors.Is(err, keyring.ErrNotFound) {
					t.Error("an old part is left:", n)
				}
			}
			entry, _ := keyring.Get(keyringService, "1")
			if old = parts("1", entry); limit > 0 && (len(entry) > limit || len(want) > limit && len(old) < 3) {
				t.Error("too long:", len(entry), len(old))
			}
		}
		writeSecret("1", long)
		entry, _ := keyring.Get(keyringService, "1")
		if err := deleteSecret("1"); err != nil {
			t.Fatal(err)
		}
		for _, n := range append(parts("1", entry), "1") {
			if _, err := keyring.Get(keyringService, n); !errors.Is(err, keyring.ErrNotFound) {
				t.Error("left after deleting:", n)
			}
		}
		if _, err := readSecret("1"); !errors.Is(err, keyring.ErrNotFound) {
			t.Error(err)
		}
	}
}
