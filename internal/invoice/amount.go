package invoice

import (
	"fmt"
	"math/big"
	"strings"
)

// Amount is money in hundredths (grosze, cents).
type Amount int64

// String is the amount as KSeF wants it: 1234.50.
func (a Amount) String() string {
	sign := ""
	if a < 0 {
		sign, a = "-", -a
	}
	return fmt.Sprintf("%s%d.%02d", sign, a/100, a%100)
}

// Polish is the amount for people: 1 234,50 (with no-break spaces).
func (a Amount) Polish() string { return PolishNumber(a.String()) }

// PolishNumber writes 1234.5 as 1 234,5.
func PolishNumber(s string) string {
	s, neg := strings.CutPrefix(s, "-")
	whole, frac, hasFrac := strings.Cut(s, ".")
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + " " + whole[i:]
	}
	if hasFrac {
		whole += "," + frac
	}
	if neg {
		whole = "-" + whole
	}
	return whole
}

// ParseDecimal reads a number typed by a person ("1 234,50") and returns it in the form
// of the XML ("1234.5"), with at most the given number of decimals.
func ParseDecimal(s string, decimals int) (string, error) {
	clean := strings.NewReplacer(" ", "", " ", "", " ", "", ",", ".").Replace(strings.TrimSpace(s))
	digits, neg := strings.CutPrefix(clean, "-")
	whole, frac, _ := strings.Cut(digits, ".")
	if whole+frac == "" || strings.Trim(whole+frac, "0123456789") != "" {
		return "", fmt.Errorf("„%s” to nie jest liczba", s)
	}
	whole, frac = strings.TrimLeft(whole, "0"), strings.TrimRight(frac, "0")
	if len(frac) > decimals {
		return "", fmt.Errorf("„%s” ma więcej niż %d miejsc po przecinku", s, decimals)
	}
	if len(whole) > 11 {
		return "", fmt.Errorf("„%s” to za duża liczba", s)
	}
	if whole == "" {
		whole = "0"
	}
	if frac != "" {
		whole += "." + frac
	}
	if neg && whole != "0" {
		whole = "-" + whole
	}
	return whole, nil
}

func rat(s string) *big.Rat {
	if r, ok := new(big.Rat).SetString(s); ok {
		return r
	}
	return new(big.Rat)
}

// round turns a value in whole units into hundredths, halves away from zero.
func round(r *big.Rat) Amount {
	r = new(big.Rat).Mul(r, big.NewRat(100, 1))
	num, den := new(big.Int).Abs(r.Num()), r.Denom()
	num.Mul(num, big.NewInt(2)).Add(num, den)
	q := num.Quo(num, new(big.Int).Mul(den, big.NewInt(2)))
	if r.Sign() < 0 {
		q.Neg(q)
	}
	return Amount(q.Int64())
}

func (a Amount) rat() *big.Rat { return big.NewRat(int64(a), 100) }

// times is the amount multiplied by a decimal, rounded.
func (a Amount) times(decimal string) Amount {
	return round(new(big.Rat).Mul(a.rat(), rat(decimal)))
}
