package invoice

import (
	"errors"
	"fmt"
	"math/big"
	"math/rand/v2"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Digits drops everything that isn't a digit.
func Digits(s string) string {
	return strings.Map(func(r rune) rune {
		if r < '0' || r > '9' {
			return -1
		}
		return r
	}, s)
}

// CleanID is a tax number or an account number without spaces and dashes.
func CleanID(s string) string {
	return strings.ToUpper(strings.NewReplacer(" ", "", "-", "", " ", "", ".", "").Replace(s))
}

var nipForm = regexp.MustCompile(`^[1-9](\d[1-9]|[1-9]\d)\d{7}$`)

// ValidNIP checks a NIP's form and its check digit.
func ValidNIP(nip string) bool {
	if !nipForm.MatchString(nip) {
		return false
	}
	return nipCheck(nip) == int(nip[9]-'0')
}

func nipCheck(nip string) int {
	sum := 0
	for i, w := range []int{6, 5, 7, 2, 3, 4, 5, 6, 7} {
		sum += w * int(nip[i]-'0')
	}
	return sum % 11
}

// RandomNIP is a valid number for a test company.
func RandomNIP() string {
	for {
		nip := fmt.Sprintf("%09d", 100000000+rand.IntN(900000000))
		if nip = fmt.Sprintf("%s%d", nip, nipCheck(nip)); ValidNIP(nip) {
			return nip
		}
	}
}

// ValidIBAN checks the two check digits. A Polish number may come without PL.
func ValidIBAN(s string) bool {
	if len(s) == 26 && Digits(s) == s {
		s = "PL" + s
	}
	if len(s) < 15 || len(s) > 34 || strings.HasPrefix(s, "PL") && len(s) != 28 {
		return false
	}
	var b strings.Builder
	for _, r := range s[4:] + s[:4] {
		switch {
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case r >= 'A' && r <= 'Z':
			fmt.Fprint(&b, r-'A'+10)
		default:
			return false
		}
	}
	n, ok := new(big.Int).SetString(b.String(), 10)
	return ok && new(big.Int).Mod(n, big.NewInt(97)).Int64() == 1
}

// ValidSWIFT checks the form of a bank's code.
// SameAccount says if two account numbers are one account, also with and without PL in front.
func SameAccount(a, b string) bool {
	return strings.TrimPrefix(CleanID(a), "PL") == strings.TrimPrefix(CleanID(b), "PL")
}

func ValidSWIFT(s string) bool { return swiftForm.MatchString(s) }

// EUCountries are the prefixes of EU VAT numbers (Greece is EL there, XI is Northern Ireland).
var EUCountries = []string{"AT", "BE", "BG", "CY", "CZ", "DE", "DK", "EE", "EL", "ES", "FI", "FR", "HR", "HU", "IE",
	"IT", "LT", "LU", "LV", "MT", "NL", "PT", "RO", "SE", "SI", "SK", "XI"}

var (
	euForm      = regexp.MustCompile(`^[0-9A-Z+*]{1,12}$`)
	emailForm   = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)
	swiftForm   = regexp.MustCompile(`^[A-Z]{6}[A-Z0-9]{2}([A-Z0-9]{3})?$`)
	countryForm = regexp.MustCompile(`^[A-Z]{2}$`)
)

type problems []error

func (p *problems) add(bad bool, format string, args ...any) {
	if bad {
		*p = append(*p, fmt.Errorf(format, args...))
	}
}

func (p *problems) text(what, s string, limit int, required bool) {
	p.add(required && strings.TrimSpace(s) == "", "%s: uzupełnij", what)
	p.add(utf8.RuneCountInString(s) > limit, "%s: najwyżej %d znaków", what, limit)
}

// Check says what is wrong with the company's data.
func (c *Company) Check() error {
	var p problems
	p.text("Nazwa firmy", c.Name, 512, true)
	p.add(!ValidNIP(c.NIP), "NIP firmy jest nieprawidłowy")
	p.text("Adres firmy", c.Address1, 512, true)
	p.text("Druga linia adresu firmy", c.Address2, 512, false)
	p.add(c.Email != "" && !emailForm.MatchString(c.Email), "Adres e-mail firmy jest nieprawidłowy")
	p.text("Telefon", c.Phone, 16, false)
	for _, a := range c.Accounts {
		p.add(!ValidIBAN(a.Number), "Numer rachunku %s jest nieprawidłowy", a.Currency)
		p.add(a.SWIFT != "" && !swiftForm.MatchString(a.SWIFT), "SWIFT rachunku %s jest nieprawidłowy", a.Currency)
		p.text("Nazwa banku", a.Bank, 256, false)
	}
	for _, f := range []string{c.NumberFormat, c.CorrectionFormat} {
		if err := CheckFormat(f); err != nil {
			p = append(p, err)
		}
	}
	p.add(c.NumberFormat == c.CorrectionFormat, "Faktury i korekty muszą mieć różne formaty numerów")
	return errors.Join(p...)
}

// Check says what is wrong with the client's data.
func (c *Client) Check() error {
	var p problems
	p.text("Nazwa nabywcy", c.Name, 512, true)
	p.text("Adres nabywcy", c.Address1, 512, true)
	p.text("Druga linia adresu nabywcy", c.Address2, 512, false)
	p.add(!countryForm.MatchString(c.Country), "Kraj nabywcy: podaj dwuliterowy kod, np. PL albo DE")
	p.add(c.Email != "" && !emailForm.MatchString(c.Email), "Adres e-mail nabywcy jest nieprawidłowy")
	switch c.IDKind {
	case IDNIP:
		p.add(!ValidNIP(c.TaxID), "NIP nabywcy jest nieprawidłowy")
	case IDEU:
		p.add(!euForm.MatchString(c.TaxID), "Numer VAT UE nabywcy jest nieprawidłowy")
		p.add(c.EUPrefix() == "", "Numer VAT UE wymaga kraju z Unii innego niż Polska")
	case IDOther:
		p.text("Numer podatkowy nabywcy", c.TaxID, 50, true)
	}
	return errors.Join(p...)
}

// EUPrefix is the country part of the client's EU VAT number, or empty outside the EU.
func (c *Client) EUPrefix() string {
	code := c.Country
	if code == "GR" {
		code = "EL"
	}
	for _, e := range EUCountries {
		if e == code {
			return e
		}
	}
	return ""
}

// CheckAccount says if the account chosen on the invoice is still the company's.
func (inv *Invoice) CheckAccount(c *Company) error {
	if inv.Account != "" && inv.PaymentForm == "6" && c.AccountFor(inv) == nil {
		return errors.New("Wybranego rachunku nie ma już w danych firmy, wybierz inny")
	}
	return nil
}

// Check says what is wrong with the invoice, before it gets its number.
func (inv *Invoice) Check(today string) error {
	var p problems
	if err := inv.Buyer.Check(); err != nil {
		p = append(p, err)
	}
	p.add(len(inv.Lines) == 0 && inv.Corrected == nil, "Dodaj przynajmniej jedną pozycję")
	for i, l := range inv.Lines {
		n := i + 1
		p.text(fmt.Sprintf("Pozycja %d, nazwa", n), l.Name, 512, true)
		p.text(fmt.Sprintf("Pozycja %d, jednostka", n), l.Unit, 256, true)
		p.text(fmt.Sprintf("Pozycja %d, PKWiU", n), l.PKWiU, 50, false)
		_, err := ParseDecimal(l.Quantity, 6)
		p.add(err != nil || rat(l.Quantity).Sign() < 0 || rat(l.Quantity).Sign() == 0 && inv.Corrected == nil,
			"Pozycja %d: ilość musi być większa od zera", n)
		_, err = ParseDecimal(l.Price, 8)
		p.add(err != nil || l.Price == "", "Pozycja %d: podaj cenę", n)
		p.add(!slices.ContainsFunc(Rates, func(r Rate) bool { return r.Code == l.Rate }), "Pozycja %d: wybierz stawkę VAT", n)
	}
	total := inv.After()
	p.add(total.Gross < 0, "Suma faktury jest ujemna")
	p.add(total.Gross == 0 && inv.Corrected == nil && len(inv.Lines) > 0, "Suma faktury to zero")

	foreign := inv.Uses("np II", "0 WDT")
	p.add(foreign && inv.Buyer.IDKind != IDEU, "Stawki „np UE” i „0%% WDT” wymagają nabywcy z numerem VAT UE")
	p.add(inv.Uses("oo") && inv.Buyer.IDKind != IDNIP, "Odwrotne obciążenie w kraju wymaga nabywcy z NIP-em")
	if inv.Uses("zw") {
		p.text("Podstawa zwolnienia z VAT", inv.ExemptionBasis, 256, true)
	}
	if inv.SaleDate != "" {
		_, err := time.Parse(time.DateOnly, inv.SaleDate)
		p.add(err != nil || inv.SaleDate < "2016-07-01", "Data sprzedaży: wpisz ją jako RRRR-MM-DD")
	}
	p.add(inv.PaymentDays < 0 || inv.PaymentDays > 365, "Termin płatności: od 0 do 365 dni")
	p.add(inv.SplitPayment && !inv.Uses("23", "8", "5"), "Podzielona płatność wymaga pozycji z VAT")
	p.text("Uwagi", inv.Notes, 3500, false)

	if k := inv.Corrected; k != nil {
		p.text("Przyczyna korekty", k.Reason, 256, true)
		p.add(!inv.LinesChanged() && !inv.BuyerChanged(), "Korekta niczego nie zmienia")
		p.add(k.Buyer.IDKind != inv.Buyer.IDKind || k.Buyer.TaxID != inv.Buyer.TaxID,
			"Numeru podatkowego nabywcy nie można skorygować. Skoryguj fakturę do zera i wystaw nową.")
	}
	return errors.Join(p...)
}
