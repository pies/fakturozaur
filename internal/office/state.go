package office

import (
	"errors"
	"strconv"
	"strings"

	"faktury/internal/invoice"
	"faktury/internal/ksef"
)

// States of a company's access to KSeF.
const (
	NoAccess  = "none"  // not set
	Connected = "ok"    // KSeF took the last login, or it was not tried since it was set
	Refused   = "error" // KSeF refused the last login
)

// KSeFState is how a company's access to KSeF is, and why it failed if it did.
func (o *Office) KSeFState(c *invoice.Company) (string, string) {
	cr, err := o.Credentials(c)
	switch {
	case err != nil:
		return Refused, err.Error()
	case cr == nil:
		return NoAccess, ""
	}
	v, _ := o.Setting(stateKey(c))
	if why, ok := strings.CutPrefix(v, "error:"); ok {
		return Refused, why
	}
	return Connected, ""
}

func stateKey(c *invoice.Company) string { return "ksef-state-" + strconv.FormatInt(c.ID, 10) }

// note keeps what came of a talk with KSeF: a success, or a refused login. Other errors (no
// connection, a refused invoice) say nothing about the access.
func (o *Office) note(c *invoice.Company, err error) {
	switch {
	case err == nil:
		o.SaveSetting(stateKey(c), "")
	case errors.Is(err, ksef.ErrLogin):
		o.SaveSetting(stateKey(c), "error:"+err.Error())
	}
}
