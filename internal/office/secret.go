package office

import (
	"crypto/rand"
	"errors"
	"fmt"
	"runtime"
	"strconv"
	"strings"

	"github.com/zalando/go-keyring"
)

// The keyrings of macOS and Windows only take short secrets, so a longer one is kept in
// parts. Its entry then says "parts:" with their number and the name of this set of parts.

var secretLimit = map[string]int{"darwin": 2000, "windows": 2000}[runtime.GOOS]

const partsMark = "parts:"

func partName(user, set string, i int) string { return fmt.Sprintf("%s#%s#%d", user, set, i) }

// parts are the names of the entries that this entry refers to.
func parts(user, entry string) []string {
	rest, ok := strings.CutPrefix(entry, partsMark)
	if !ok {
		return nil
	}
	count, set, _ := strings.Cut(rest, ":")
	n, _ := strconv.Atoi(count)
	var names []string
	for i := range n {
		names = append(names, partName(user, set, i))
	}
	return names
}

func readSecret(user string) (string, error) {
	entry, err := keyring.Get(keyringService, user)
	if err != nil {
		return "", err
	}
	names := parts(user, entry)
	if names == nil {
		return entry, nil
	}
	var b strings.Builder
	for _, n := range names {
		p, err := keyring.Get(keyringService, n)
		if err != nil {
			return "", fmt.Errorf("niepełny wpis: %w", errors.New(err.Error())) // not ErrNotFound: there is one
		}
		b.WriteString(p)
	}
	return b.String(), nil
}

// writeSecret changes the main entry last, so a failure leaves the old secret as it was.
func writeSecret(user, secret string) error {
	old, err := keyring.Get(keyringService, user)
	if err != nil && !errors.Is(err, keyring.ErrNotFound) {
		return err
	}
	entry := secret
	if secretLimit > 0 && len(secret) > secretLimit {
		set := rand.Text()[:8]
		n := 0
		for rest := secret; rest != ""; n++ {
			size := min(secretLimit, len(rest))
			if err := keyring.Set(keyringService, partName(user, set, n), rest[:size]); err != nil {
				for i := range n {
					keyring.Delete(keyringService, partName(user, set, i))
				}
				return err
			}
			rest = rest[size:]
		}
		entry = fmt.Sprintf("%s%d:%s", partsMark, n, set)
	}
	if err := keyring.Set(keyringService, user, entry); err != nil {
		for _, n := range parts(user, entry) {
			keyring.Delete(keyringService, n)
		}
		return err
	}
	for _, n := range parts(user, old) {
		keyring.Delete(keyringService, n)
	}
	return nil
}

func deleteSecret(user string) error {
	entry, err := keyring.Get(keyringService, user)
	if err != nil {
		return err
	}
	if err := keyring.Delete(keyringService, user); err != nil {
		return err
	}
	for _, n := range parts(user, entry) {
		if err := keyring.Delete(keyringService, n); err != nil && !errors.Is(err, keyring.ErrNotFound) {
			return err
		}
	}
	return nil
}
