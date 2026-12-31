// Package invoice has the invoices: their data, sums, checks, numbers and the FA(3) XML.
package invoice

import (
	"errors"
	"math/big"
	"slices"
	"strings"
	"time"
)

// Env is the KSeF environment of a company.
type Env string

const (
	Test Env = "test"
	Prod Env = "prod"
)

// Company issues invoices.
type Company struct {
	ID       int64     `json:"-"`
	Env      Env       `json:"env"`
	Name     string    `json:"name"`
	Short    string    `json:"short,omitempty"` // in the menu, if not the name without its legal form
	NIP      string    `json:"nip"`
	Address1 string    `json:"address1"`
	Address2 string    `json:"address2"`
	Email    string    `json:"email"`
	Phone    string    `json:"phone"`
	Accounts []Account `json:"accounts"`

	NumberFormat     string `json:"numberFormat"`
	CorrectionFormat string `json:"correctionFormat"`
	DefaultRate      string `json:"defaultRate"`
	ExemptionBasis   string `json:"exemptionBasis"`
	PaymentDays      int    `json:"paymentDays"`
	CashMethod       bool   `json:"cashMethod"`

	Hidden bool `json:"hidden,omitempty"` // in the archive: kept, but not offered any more
}

// legalForms end the names of companies.
var legalForms = []string{"sp. z o.o", "sp.z o.o", "sp. z o. o", "spółka z ograniczoną", "s.a", "sa", "spółka akcyjna",
	"sp. k", "sp.k", "spółka komandytowa", "sp. j", "sp.j", "spółka jawna", "s.c", "sc", "spółka cywilna", "p.s.a", "psa", "prosta spółka"}

// ShortName is the short name, or the name without its legal form.
func (c *Company) ShortName() string {
	if s := strings.TrimSpace(c.Short); s != "" {
		return s
	}
	name := c.Name
	lower := strings.ToLower(name)
	for _, f := range legalForms {
		for at := 0; ; {
			i := strings.Index(lower[at:], strings.TrimSpace(f))
			if i < 0 {
				break
			}
			i += at
			end := i + len(strings.TrimSpace(f))
			if i > 0 && lower[i-1] == ' ' && (end == len(lower) || strings.ContainsRune(" .,", rune(lower[end]))) {
				name, lower = name[:i], lower[:i]
				break
			}
			at = end
		}
	}
	if s := strings.Trim(name, " ,-–\"'„”“"); s != "" {
		return s
	}
	return c.Name
}

// Account is a bank account for invoices in one currency.
type Account struct {
	Currency string `json:"currency"`
	Number   string `json:"number"`
	SWIFT    string `json:"swift"`
	Bank     string `json:"bank"`
}

// AccountFor is where the invoice is to be paid: the account chosen on it, or the first one in
// its currency. Nil if there is none, also when the chosen one is not in the company any more.
func (c *Company) AccountFor(inv *Invoice) *Account {
	if inv.Account == "" {
		return c.Account(inv.Currency)
	}
	for i := range c.Accounts {
		if c.Accounts[i].Number == inv.Account {
			return &c.Accounts[i]
		}
	}
	return nil
}

// Account is the first account for a currency, or nil.
func (c *Company) Account(currency string) *Account {
	for i := range c.Accounts {
		if c.Accounts[i].Currency == currency && c.Accounts[i].Number != "" {
			return &c.Accounts[i]
		}
	}
	return nil
}

// IDKind says what a client's tax number is.
type IDKind string

const (
	IDNIP   IDKind = "nip"
	IDEU    IDKind = "ue"
	IDOther IDKind = "inny"
	IDNone  IDKind = "brak"
)

// Client is who an invoice is for.
type Client struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	IDKind   IDKind `json:"idKind"`
	TaxID    string `json:"taxId"` // an EU number has no country prefix here
	Country  string `json:"country"`
	Address1 string `json:"address1"`
	Address2 string `json:"address2"`
	Email    string `json:"email"`
	Language string `json:"language"`         // of new invoices
	Ref      string `json:"ref,omitempty"`    // its id where it was imported from
	Hidden   bool   `json:"hidden,omitempty"` // in the archive: kept, but not offered any more
}

// Languages are the languages of the PDF. The XML has none: its fields are the same for all.
var Languages = []struct{ Code, Label string }{{"pl", "polski"}, {"en", "angielski"}, {"pl+en", "polski + angielski"}}

// Kind is the type of a document, as in the XML.
type Kind string

const (
	Regular    Kind = "VAT"
	Correction Kind = "KOR"
)

// Status is how far an invoice is on its way to KSeF.
type Status string

const (
	Draft    Status = "draft"
	Sending  Status = "sending" // it may have reached KSeF, the answer isn't known
	Accepted Status = "accepted"
	Imported Status = "imported" // issued elsewhere, kept here to read
)

// Line is one position. Quantity and Price are decimals with a dot.
type Line struct {
	Name     string `json:"name"`
	Quantity string `json:"quantity"`
	Unit     string `json:"unit"`
	Price    string `json:"price"`
	Rate     string `json:"rate"`
	PKWiU    string `json:"pkwiu,omitempty"` // the class of the goods or service, if given
}

// Net is the value of the line without VAT.
func (l Line) Net() Amount {
	return round(new(big.Rat).Mul(rat(l.Quantity), rat(l.Price)))
}

// Product is a line to use again.
type Product struct {
	ID    int64  `json:"-"`
	Name  string `json:"name"`
	Unit  string `json:"unit"`
	Price string `json:"price"`
	Rate  string `json:"rate"`
	Ref   string `json:"ref,omitempty"`
	PKWiU string `json:"pkwiu,omitempty"`

	Clients []int64 `json:"clients,omitempty"` // whom it is for, nobody means everybody
	Hidden  bool    `json:"hidden,omitempty"`  // in the archive: kept, but not offered any more
}

// For says if the product is for this client.
func (p *Product) For(client int64) bool {
	return len(p.Clients) == 0 || slices.Contains(p.Clients, client)
}

// Check says what is wrong with the product.
func (p *Product) Check() error {
	var all problems
	all.text("Nazwa", p.Name, 512, true)
	all.text("Jednostka", p.Unit, 256, true)
	all.text("PKWiU", p.PKWiU, 50, false)
	_, err := ParseDecimal(p.Price, 8)
	all.add(err != nil, "Cena jest nieprawidłowa")
	return errors.Join(all...)
}

// Archive is what an imported invoice says about itself. Its sums are not worked out again.
type Archive struct {
	Ref         string `json:"ref"`
	Kind        string `json:"kind"` // in words
	Net         Amount `json:"net"`
	VAT         Amount `json:"vat"`
	Gross       Amount `json:"gross"`
	Due         string `json:"due"`
	Correctable bool   `json:"correctable"` // a plain invoice that is understood completely
}

// Corrected is what a correction says about the invoice it corrects.
type Corrected struct {
	RootID     int64  `json:"rootId"` // the original invoice, also for a later correction
	Number     string `json:"number"`
	KSeFNumber string `json:"ksefNumber"`
	IssueDate  string `json:"issueDate"`
	Lines      []Line `json:"lines"` // before this correction
	Buyer      Client `json:"buyer"`
	Reason     string `json:"reason"`
	Effect     string `json:"effect"` // TypKorekty: 1, 2, 3 or empty
}

// Delivery is the invoice's way through KSeF.
type Delivery struct {
	Session    string    `json:"session,omitempty"`
	Reference  string    `json:"reference,omitempty"`
	KSeFNumber string    `json:"ksefNumber,omitempty"`
	AcceptedAt time.Time `json:"acceptedAt,omitzero"`
	Error      string    `json:"error,omitempty"` // why KSeF refused it last time
}

// Invoice is an invoice or a correction. A draft has no number, issue date or seller: it
// gets them when it is sent, as KSeF wants the day of sending there.
type Invoice struct {
	ID        int64  `json:"-"`
	CompanyID int64  `json:"-"`
	Status    Status `json:"-"`
	Number    string `json:"-"`

	Kind      Kind    `json:"kind"`
	Seq       int     `json:"seq"` // the number's counter; 0 if it doesn't follow the format
	IssueDate string  `json:"issueDate"`
	SaleDate  string  `json:"saleDate"` // empty: the day of issue
	Seller    Company `json:"seller"`
	Buyer     Client  `json:"buyer"`
	Currency  string  `json:"currency"`
	Lines     []Line  `json:"lines"`

	RateNBP   string `json:"rateNBP"` // PLN for one unit of the currency
	RateDate  string `json:"rateDate"`
	RateTable string `json:"rateTable"`

	PaymentForm    string `json:"paymentForm"` // FormaPlatnosci
	PaymentDays    int    `json:"paymentDays"`
	Account        string `json:"account,omitempty"` // the number of the seller's account; empty: the first one in the currency
	SplitPayment   bool   `json:"splitPayment"`
	ReverseCharge  bool   `json:"reverseCharge"`
	ExemptionBasis string `json:"exemptionBasis"`
	Notes          string `json:"notes"`
	Language       string `json:"language"`

	Corrected *Corrected `json:"corrected,omitempty"`
	Archive   *Archive   `json:"archive,omitempty"`
	Delivery  Delivery   `json:"delivery"`
	Hidden    bool       `json:"hidden,omitempty"` // in the archive: kept, but not offered any more

	XML []byte `json:"-"` // exactly what was sent
	UPO []byte `json:"-"`
	PDF []byte `json:"-"` // the original one of an imported invoice
}

// Template is an invoice to make again, by hand or every month.
type Template struct {
	ID        int64   `json:"-"`
	CompanyID int64   `json:"-"`
	Name      string  `json:"name"`
	Day       int     `json:"day"`     // of the month, for a new draft; 0 is only by hand
	LastRun   string  `json:"lastRun"` // the month of the last one, as 2026-12
	Invoice   Invoice `json:"invoice"`
	Hidden    bool    `json:"hidden,omitempty"` // in the archive: kept, but not offered any more
}

// Rate is a VAT rate as KSeF calls it.
type Rate struct {
	Code    string
	Label   string // in the editor
	Hint    string // when to use it
	Short   string // on the PDF
	Percent int64
	net     string // the fields of the sums
	vat     string
}

// Rates are the rates one can choose.
var Rates = []Rate{
	{"23", "23%", "Stawka podstawowa", "23%", 23, "P_13_1", "P_14_1"},
	{"8", "8%", "Stawka obniżona", "8%", 8, "P_13_2", "P_14_2"},
	{"5", "5%", "Stawka obniżona", "5%", 5, "P_13_3", "P_14_3"},
	{"0 KR", "0% kraj", "Stawka 0% w kraju", "0%", 0, "P_13_6_1", ""},
	{"0 WDT", "0% WDT", "Towary dla firmy z innego kraju Unii", "0%", 0, "P_13_6_2", ""},
	{"0 EX", "0% eksport", "Towary wywożone poza Unię", "0%", 0, "P_13_6_3", ""},
	{"zw", "zw", "Zwolnienie z VAT", "zw", 0, "P_13_7", ""},
	{"np I", "np", "Sprzedaż poza Polską, np. usługi dla firmy spoza Unii", "np", 0, "P_13_8", ""},
	{"np II", "np UE", "Usługi dla firmy z innego kraju Unii (art. 100 ust. 1 pkt 4)", "np", 0, "P_13_9", ""},
	{"oo", "oo", "Odwrotne obciążenie w kraju", "oo", 0, "P_13_10", ""},
}

// FindRate is the rate with this code. An old invoice may have one that isn't known.
func FindRate(code string) Rate {
	if i := slices.IndexFunc(Rates, func(r Rate) bool { return r.Code == code }); i >= 0 {
		return Rates[i]
	}
	return Rate{Code: code, Label: code, Short: code}
}

// Sum is the total of one VAT rate.
type Sum struct {
	Rate   Rate
	Net    Amount
	VAT    Amount
	VATPLN Amount // for an invoice in another currency
}

// Totals are the sums of an invoice, for a correction the differences.
type Totals struct {
	Sums            []Sum
	Net, VAT, Gross Amount
	VATPLN          Amount
}

func total(lines []Line, rateNBP string) Totals {
	var t Totals
	for _, r := range Rates {
		s, found := Sum{Rate: r}, false
		for _, l := range lines {
			if l.Rate == r.Code {
				s.Net += l.Net()
				found = true
			}
		}
		if !found {
			continue
		}
		s.VAT = round(new(big.Rat).Mul(s.Net.rat(), big.NewRat(r.Percent, 100)))
		if rateNBP != "" {
			s.VATPLN = s.VAT.times(rateNBP)
		}
		t.add(s)
	}
	return t
}

func (t *Totals) add(s Sum) {
	t.Sums = append(t.Sums, s)
	t.Net += s.Net
	t.VAT += s.VAT
	t.VATPLN += s.VATPLN
	t.Gross += s.Net + s.VAT
}

// After are the sums of the lines as they are, also for a correction.
func (inv *Invoice) After() Totals { return total(inv.Lines, inv.RateNBP) }

// Before are the sums before a correction.
func (inv *Invoice) Before() Totals {
	if inv.Corrected == nil {
		return Totals{}
	}
	return total(inv.Corrected.Lines, inv.RateNBP)
}

// Totals are the sums the invoice documents.
func (inv *Invoice) Totals() Totals {
	if a := inv.Archive; a != nil {
		return Totals{Net: a.Net, VAT: a.VAT, Gross: a.Gross}
	}
	after := inv.After()
	if inv.Corrected == nil {
		return after
	}
	before := inv.Before()
	var t Totals
	for _, r := range Rates {
		s, found := Sum{Rate: r}, false
		for sign, side := range map[Amount][]Sum{1: after.Sums, -1: before.Sums} {
			for _, x := range side {
				if x.Rate.Code == r.Code {
					s.Net += sign * x.Net
					s.VAT += sign * x.VAT
					s.VATPLN += sign * x.VATPLN
					found = true
				}
			}
		}
		if found {
			t.add(s)
		}
	}
	return t
}

// LinesChanged says if a correction changes lines, and not only the buyer's data.
func (inv *Invoice) LinesChanged() bool {
	return inv.Corrected != nil && !slices.Equal(inv.Corrected.Lines, inv.Lines)
}

// BuyerChanged says if a correction changes the buyer's name or address.
func (inv *Invoice) BuyerChanged() bool {
	if inv.Corrected == nil {
		return false
	}
	a, b := inv.Corrected.Buyer, inv.Buyer
	return a.Name != b.Name || a.Address1 != b.Address1 || a.Address2 != b.Address2 || a.Country != b.Country
}

func (inv *Invoice) allLines() []Line {
	if inv.Corrected == nil {
		return inv.Lines
	}
	return slices.Concat(inv.Corrected.Lines, inv.Lines)
}

// Uses says if a line has one of these rates.
func (inv *Invoice) Uses(codes ...string) bool {
	return slices.ContainsFunc(inv.allLines(), func(l Line) bool { return slices.Contains(codes, l.Rate) })
}

// IsReverseCharge says if the invoice needs the words "odwrotne obciążenie".
func (inv *Invoice) IsReverseCharge() bool {
	return inv.Uses("oo", "np II") || inv.ReverseCharge && inv.Uses("np I")
}

// ShowsRate says if the invoice gives the NBP rate: any in a foreign currency, also without VAT,
// as inFakt does.
func (inv *Invoice) ShowsRate() bool {
	return inv.Currency != "" && inv.Currency != "PLN"
}

// NeedsRate says if VAT has to be given in PLN.
func (inv *Invoice) NeedsRate() bool {
	return inv.Currency != "PLN" && inv.Uses("23", "8", "5")
}

// DueDate is when the payment is due; empty if it isn't a transfer.
func (inv *Invoice) DueDate() string {
	if inv.Archive != nil {
		return inv.Archive.Due
	}
	d, err := time.Parse(time.DateOnly, inv.IssueDate)
	if err != nil || inv.PaymentForm != "6" {
		return ""
	}
	return d.AddDate(0, 0, inv.PaymentDays).Format(time.DateOnly)
}

// RateDay is the day whose previous working day gives the NBP rate (art. 31a): the sale,
// or the issue of the invoice if that comes first.
func (inv *Invoice) RateDay(issue string) string {
	if inv.SaleDate != "" && inv.SaleDate < issue {
		return inv.SaleDate
	}
	return issue
}

// PaymentForms are the forms of payment one can choose.
var PaymentForms = []struct{ Code, Label, English string }{
	{"6", "przelew", "bank transfer"},
	{"1", "gotówka", "cash"},
	{"2", "karta", "card"},
	{"7", "płatność mobilna", "mobile payment"},
}

// Copy is a new draft with the same content.
func (inv *Invoice) Copy() *Invoice {
	c := *inv
	c.ID, c.Status, c.Number, c.Seq = 0, Draft, "", 0
	c.IssueDate, c.SaleDate, c.Seller = "", "", Company{}
	c.RateNBP, c.RateDate, c.RateTable = "", "", ""
	c.Kind, c.Corrected = Regular, nil
	c.Archive, c.Delivery, c.XML, c.UPO, c.PDF = nil, Delivery{}, nil, nil, nil
	c.Lines = slices.Clone(inv.Lines)
	c.Hidden = false
	return &c
}

// Correct is a draft of a correction to this accepted invoice. If it is a correction
// itself, the new one starts from what it made of the original.
func (inv *Invoice) Correct() *Invoice {
	c := inv.Copy()
	c.Kind = Correction
	c.SaleDate = inv.SaleDate
	if c.SaleDate == "" && inv.Corrected == nil {
		c.SaleDate = inv.IssueDate
	}
	c.RateNBP, c.RateDate, c.RateTable = inv.RateNBP, inv.RateDate, inv.RateTable
	k := &Corrected{RootID: inv.ID, Number: inv.Number, KSeFNumber: inv.Delivery.KSeFNumber, IssueDate: inv.IssueDate}
	if o := inv.Corrected; o != nil {
		k.RootID, k.Number, k.KSeFNumber, k.IssueDate = o.RootID, o.Number, o.KSeFNumber, o.IssueDate
	}
	k.Lines, k.Buyer = slices.Clone(inv.Lines), inv.Buyer
	c.Corrected = k
	return c
}
