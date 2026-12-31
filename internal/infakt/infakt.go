// Package infakt reads a company, its clients, products and invoices from inFakt (API v3). It changes
// nothing there, except that inFakt marks an invoice as printed when its PDF is read.
package infakt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"faktury/internal/invoice"
)

// API is an inFakt account.
type API struct {
	Key      string
	Base     string
	Wait     time.Duration // after too many requests
	Progress func(string)
}

// New reads the account of this key. Progress hears what is going on.
func New(key string, progress func(string)) *API {
	return &API{Key: key, Base: "https://api.infakt.pl/v3", Wait: time.Minute, Progress: progress}
}

var client = http.Client{Timeout: 90 * time.Second,
	// The key must not follow a redirect to another server.
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// ErrDenied is for a wrong key, or one without the permission.
var ErrDenied = errors.New("klucz jest nieprawidłowy albo nie ma potrzebnego uprawnienia")

// ErrNoPrints is for an account that used up its limit of PDFs.
var ErrNoPrints = errors.New("inFakt nie pozwala pobrać więcej PDF-ów")

func (a *API) get(ctx context.Context, path string, query url.Values) ([]byte, error) {
	address := a.Base + path
	if len(query) > 0 {
		address += "?" + query.Encode()
	}
	for attempt := 1; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, "GET", address, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("X-inFakt-ApiKey", a.Key)
		resp, err := client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("brak połączenia z inFaktem: %w", err)
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
		resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("przerwane połączenie z inFaktem: %w", err)
		}
		if resp.StatusCode == http.StatusOK {
			return body, nil
		}
		if resp.StatusCode == http.StatusTooManyRequests && attempt <= 4 {
			a.Progress("inFakt prosi o przerwę, czekam…")
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(attempt) * a.Wait):
			}
			continue
		}
		var e struct {
			Error any    `json:"error"`
			Limit string `json:"limit"`
		}
		json.Unmarshal(body, &e)
		if e.Limit == "cant_print_invoice" {
			return nil, ErrNoPrints
		}
		if e.Error == nil {
			e.Error = "błąd HTTP " + strconv.Itoa(resp.StatusCode)
		}
		if resp.StatusCode == http.StatusUnauthorized {
			return nil, fmt.Errorf("inFakt: %v (%w)", e.Error, ErrDenied)
		}
		return nil, fmt.Errorf("inFakt: %v", e.Error)
	}
}

func all[T any](ctx context.Context, a *API, path, what string) ([]T, error) {
	var out []T
	for {
		a.Progress(fmt.Sprintf("Pobieram %s: %d", what, len(out)))
		body, err := a.get(ctx, path, url.Values{"offset": {strconv.Itoa(len(out))}, "limit": {"100"}, "order": {"id"}})
		if err != nil {
			return nil, err
		}
		var page struct {
			Metainfo struct {
				Total *int `json:"total_count"`
			} `json:"metainfo"`
			Entities []T `json:"entities"`
		}
		if err := json.Unmarshal(body, &page); err != nil {
			return nil, fmt.Errorf("niezrozumiała odpowiedź inFaktu (%s): %w", what, err)
		}
		out = append(out, page.Entities...)
		total := page.Metainfo.Total
		if total != nil && len(out) >= *total {
			return out, nil
		}
		if len(page.Entities) == 0 {
			if total != nil {
				return nil, fmt.Errorf("inFakt podał tylko %d z %d (%s)", len(out), *total, what)
			}
			return out, nil
		}
	}
}

// Company is the account's owner. It has only what inFakt knows.
func (a *API) Company(ctx context.Context) (*invoice.Company, error) {
	a.Progress("Pobieram dane firmy")
	body, err := a.get(ctx, "/account/details.json", nil)
	if errors.Is(err, ErrDenied) {
		return nil, fmt.Errorf("nie da się odczytać danych firmy, klucz potrzebuje uprawnienia api:account:read: %w", err)
	}
	if err != nil {
		return nil, err
	}
	var d struct {
		Company struct {
			Name   string `json:"company_name"`
			First  string `json:"first_name"`
			Last   string `json:"last_name"`
			Line   string `json:"street"`
			Street string `json:"street_name"`
			House  string `json:"street_number"`
			Flat   string `json:"flat_number"`
			City   string `json:"city"`
			Post   string `json:"postal_code"`
			NIP    string `json:"tax_id"`
			Phone  string `json:"phone_number"`
		} `json:"company_data"`
	}
	if err := json.Unmarshal(body, &d); err != nil {
		return nil, fmt.Errorf("niezrozumiała odpowiedź inFaktu (dane firmy): %w", err)
	}
	x := d.Company
	b := buyer(x.Name, x.First, x.Last, x.Street, x.House, x.Flat, x.Post, x.City, "PL", x.NIP)
	if x.Street == "" && x.Line != "" {
		b.Address1, b.Address2 = strings.TrimSpace(x.Line), strings.TrimSpace(x.Post+" "+x.City)
	}
	c := &invoice.Company{Name: b.Name, NIP: b.TaxID, Address1: b.Address1, Address2: b.Address2, Phone: strings.ReplaceAll(x.Phone, " ", "")}
	if len(c.Phone) > 16 {
		c.Phone = ""
	}
	return c, nil
}

// Accounts are the bank accounts, one for each currency, and the numbers of those left out.
func (a *API) Accounts(ctx context.Context) (accounts []invoice.Account, skipped []string, err error) {
	raw, err := all[struct {
		Bank     string `json:"bank_name"`
		Number   string `json:"account_number"`
		SWIFT    string `json:"swift"`
		Default  bool   `json:"default"`
		Currency string `json:"currency"`
	}](ctx, a, "/bank_accounts.json", "rachunki")
	if errors.Is(err, ErrDenied) {
		return nil, nil, fmt.Errorf("nie da się odczytać rachunków, klucz potrzebuje uprawnienia api:sensitive:bank_accounts:read: %w", err)
	}
	if err != nil {
		return nil, nil, err
	}
	var have []string
	for _, first := range []bool{true, false} { // the default account wins
		for _, r := range raw {
			if r.Default != first {
				continue
			}
			x := invoice.Account{Currency: strings.ToUpper(r.Currency), Number: invoice.CleanID(r.Number), SWIFT: invoice.CleanID(r.SWIFT), Bank: strings.TrimSpace(r.Bank)}
			if x.Currency == "" {
				x.Currency = "PLN"
			}
			if !invoice.ValidSWIFT(x.SWIFT) {
				x.SWIFT = ""
			}
			if slices.ContainsFunc(have, func(n string) bool { return invoice.SameAccount(n, x.Number) }) || !invoice.ValidIBAN(x.Number) {
				skipped = append(skipped, x.Currency+" "+x.Number)
				continue
			}
			have = append(have, x.Number)
			accounts = append(accounts, x)
		}
	}
	return accounts, skipped, nil
}

// Clients are the account's clients.
func (a *API) Clients(ctx context.Context) ([]*invoice.Client, error) {
	raw, err := all[struct {
		UUID    string `json:"uuid"`
		Company string `json:"company_name"`
		First   string `json:"first_name"`
		Last    string `json:"last_name"`
		Street  string `json:"street"`
		House   string `json:"street_number"`
		Flat    string `json:"flat_number"`
		City    string `json:"city"`
		Post    string `json:"postal_code"`
		Country string `json:"country"`
		NIP     string `json:"nip"`
		Email   string `json:"email"`
	}](ctx, a, "/clients.json", "klientów")
	var out []*invoice.Client
	for _, c := range raw {
		x := buyer(c.Company, c.First, c.Last, c.Street, c.House, c.Flat, c.Post, c.City, c.Country, c.NIP)
		email, _, _ := strings.Cut(c.Email, ",")
		x.Email, x.Ref = strings.TrimSpace(email), c.UUID
		out = append(out, &x)
	}
	return out, err
}

func buyer(company, first, last, street, house, flat, post, city, country, tax string) invoice.Client {
	c := invoice.Client{Name: strings.TrimSpace(company), Country: strings.ToUpper(country), Language: "pl"}
	if c.Name == "" {
		c.Name = strings.TrimSpace(first + " " + last)
	}
	c.Address1 = strings.TrimSpace(street + " " + house)
	if flat != "" {
		c.Address1 += "/" + flat
	}
	c.Address2 = strings.TrimSpace(post + " " + city)
	if c.Address1 == "" {
		c.Address1, c.Address2 = c.Address2, ""
	}
	switch c.Country {
	case "":
		c.Country = "PL"
	case "EL":
		c.Country = "GR" // as in addresses; its VAT number still starts with EL
	}
	if c.Country != "PL" {
		c.Language = "pl+en"
	}
	c.TaxID = invoice.CleanID(tax)
	switch {
	case c.TaxID == "":
		c.IDKind = invoice.IDNone
	case c.Country == "PL":
		c.IDKind, c.TaxID = invoice.IDNIP, strings.TrimPrefix(c.TaxID, "PL")
	case c.EUPrefix() != "":
		c.IDKind, c.TaxID = invoice.IDEU, strings.TrimPrefix(c.TaxID, c.EUPrefix())
	default:
		c.IDKind = invoice.IDOther
	}
	return c
}

// decimal turns hundredths into a price.
func decimal(hundredths int64) string {
	s, _ := invoice.ParseDecimal(invoice.Amount(hundredths).String(), 2)
	return s
}

// rate is KSeF's name of an inFakt rate. inFakt has one 0% and one "np" for all countries.
func rate(symbol string, c *invoice.Client) string {
	s := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(symbol), "%"))
	home, union := c.Country == "PL", c.IDKind == invoice.IDEU
	switch {
	case s == "23" || s == "8" || s == "5" || s == "zw" || s == "oo":
		return s
	case s == "0" && home:
		return "0 KR"
	case s == "0" && union:
		return "0 WDT"
	case s == "0":
		return "0 EX"
	case strings.HasPrefix(s, "np") && union:
		return "np II"
	case strings.HasPrefix(s, "np"):
		return "np I"
	}
	return symbol
}

// Products are the account's products.
func (a *API) Products(ctx context.Context) ([]*invoice.Product, error) {
	raw, err := all[struct {
		UUID  string `json:"uuid"`
		Name  string `json:"name"`
		Unit  string `json:"unit"`
		Tax   string `json:"tax_symbol"`
		Price int64  `json:"unit_net_price"`
		PKWiU string `json:"pkwiu"`
	}](ctx, a, "/products.json", "produkty")
	var out []*invoice.Product
	for _, p := range raw {
		x := &invoice.Product{Name: strings.TrimSpace(p.Name), Unit: p.Unit, Price: decimal(p.Price), Ref: p.UUID, PKWiU: strings.TrimSpace(p.PKWiU),
			Rate: rate(p.Tax, &invoice.Client{Country: "PL"})}
		if x.Unit == "" {
			x.Unit = "szt."
		}
		out = append(out, x)
	}
	return out, err
}

type document struct {
	ID        int64  `json:"id"`
	UUID      string `json:"uuid"`
	Parent    *int64 `json:"parent_id"`
	Number    string `json:"number"`
	Currency  string `json:"currency"`
	Notes     string `json:"notes"`
	Kind      string `json:"kind"`
	Payment   string `json:"payment_method"`
	Split     bool   `json:"split_payment"`
	VATDate   string `json:"vat_date_value"`
	Issued    string `json:"invoice_date"`
	Sold      string `json:"sale_date"`
	Due       string `json:"payment_date"`
	Net       int64  `json:"net_price"`
	Tax       int64  `json:"tax_price"`
	Gross     int64  `json:"gross_price"`
	Company   string `json:"client_company_name"`
	First     string `json:"client_first_name"`
	Last      string `json:"client_last_name"`
	Street    string `json:"client_street"`
	House     string `json:"client_street_number"`
	Flat      string `json:"client_flat_number"`
	City      string `json:"client_city"`
	Post      string `json:"client_post_code"`
	TaxCode   string `json:"client_tax_code"`
	Country   string `json:"client_country"`
	Exemption *int64 `json:"vat_exemption_reason"`
	KSeF      string `json:"ksef_number"`
	Reason    string `json:"correction_reason"`
	Corrects  string `json:"corrected_invoice_number"`
	Services  []struct {
		Name       string      `json:"name"`
		Tax        string      `json:"tax_symbol"`
		Unit       string      `json:"unit"`
		Quantity   json.Number `json:"quantity"`
		Price      int64       `json:"unit_net_price"`
		Correction *bool       `json:"correction"` // false for the state before
		PKWiU      string      `json:"pkwiu"`
	} `json:"services"`
}

var kinds = map[string]string{"vat": "Faktura VAT", "margin": "Faktura marża", "advance": "Faktura zaliczkowa", "correction": "Faktura korygująca",
	"margin_correction": "Korekta faktury marża", "margin_advance": "Faktura zaliczkowa marża", "final": "Faktura końcowa",
	"margin_final": "Faktura końcowa marża", "fiscal_report": "Raport z kasy fiskalnej", "internal": "Faktura wewnętrzna"}

var payments = map[string]string{"cash": "1", "card": "2"}

// Invoices are the account's invoices and corrections, without pro formas.
func (a *API) Invoices(ctx context.Context) ([]*invoice.Invoice, error) {
	plain, err := all[document](ctx, a, "/invoices.json", "faktury")
	if err != nil {
		return nil, err
	}
	corrections, err := all[document](ctx, a, "/corrective_invoices.json", "korekty")
	if err != nil {
		return nil, err
	}
	bases := map[int64]string{}
	if slices.ContainsFunc(plain, func(d document) bool { return d.Exemption != nil }) {
		list, err := all[struct {
			ID     int64  `json:"id"`
			Rule   string `json:"legal_basis_rule"`
			Source string `json:"legal_basis_source"`
		}](ctx, a, "/vat_exemptions.json", "podstawy zwolnień")
		if err != nil {
			return nil, err
		}
		for _, b := range list {
			bases[b.ID] = strings.TrimSpace(b.Rule + " " + b.Source)
		}
	}
	corrected := map[int64]bool{}
	for _, d := range corrections {
		if d.Parent != nil {
			corrected[*d.Parent] = true
		}
	}
	var out []*invoice.Invoice
	seen := map[string]bool{}
	for _, d := range append(plain, corrections...) {
		if d.Kind == "proforma" || seen[d.UUID] {
			continue
		}
		seen[d.UUID] = true
		out = append(out, d.invoice(bases, corrected[d.ID]))
	}
	return out, nil
}

func (d *document) invoice(bases map[int64]string, corrected bool) *invoice.Invoice {
	i := &invoice.Invoice{Kind: invoice.Regular, Number: d.Number, IssueDate: d.Issued, SaleDate: d.Sold, Currency: d.Currency,
		Notes: d.Notes, SplitPayment: d.Split, PaymentForm: "6", Language: "pl",
		Buyer: buyer(d.Company, d.First, d.Last, d.Street, d.House, d.Flat, d.Post, d.City, d.Country, d.TaxCode)}
	i.Language = i.Buyer.Language
	if f := payments[d.Payment]; f != "" {
		i.PaymentForm = f
	}
	from, e1 := time.Parse(time.DateOnly, d.Issued)
	to, e2 := time.Parse(time.DateOnly, d.Due)
	if e1 == nil && e2 == nil && !to.Before(from) {
		i.PaymentDays = int(to.Sub(from).Hours() / 24)
	}
	if d.Exemption != nil {
		i.ExemptionBasis = bases[*d.Exemption]
	}
	i.Delivery.KSeFNumber = d.KSeF
	i.Seller.CashMethod = d.VATDate == "paid_date"
	for _, s := range d.Services {
		if s.Correction != nil && !*s.Correction {
			continue
		}
		q, err := invoice.ParseDecimal(s.Quantity.String(), 6)
		if err != nil {
			q = s.Quantity.String()
		}
		unit := s.Unit
		if unit == "" {
			unit = "szt."
		}
		i.Lines = append(i.Lines, invoice.Line{Name: strings.TrimSpace(s.Name), Quantity: q, Unit: unit, Price: decimal(s.Price), Rate: rate(s.Tax, &i.Buyer), PKWiU: strings.TrimSpace(s.PKWiU)})
	}
	i.ReverseCharge = i.Uses("np I")
	kind := kinds[d.Kind]
	if kind == "" {
		kind = d.Kind
	}
	if d.Corrects != "" {
		kind += " do " + d.Corrects
	}
	if d.Reason != "" {
		kind += " (" + d.Reason + ")"
	}
	// A correction starts from the lines, so they have to give the sums that were issued.
	t := i.After()
	i.Archive = &invoice.Archive{Ref: d.UUID, Kind: kind, Net: invoice.Amount(d.Net), VAT: invoice.Amount(d.Tax), Gross: invoice.Amount(d.Gross), Due: d.Due,
		Correctable: d.Kind == "vat" && !corrected && t.Net == invoice.Amount(d.Net) && t.VAT == invoice.Amount(d.Tax)}
	return i
}

func folder(i *invoice.Invoice) string {
	if strings.HasPrefix(i.Archive.Kind, "Faktura korygująca") || strings.HasPrefix(i.Archive.Kind, "Korekta") {
		return "/corrective_invoices/"
	}
	return "/invoices/"
}

// PDF is the original PDF of an invoice.
func (a *API) PDF(ctx context.Context, i *invoice.Invoice) ([]byte, error) {
	locale := map[string]string{"en": "en", "pl+en": "pe"}[i.Language]
	if locale == "" {
		locale = "pl"
	}
	b, err := a.get(ctx, folder(i)+url.PathEscape(i.Archive.Ref)+"/pdf.json", url.Values{"document_type": {"regular"}, "locale": {locale}})
	if err == nil && !strings.HasPrefix(string(b), "%PDF") {
		return nil, errors.New("inFakt nie podał PDF-a")
	}
	return b, err
}

// XML is the invoice as it is in KSeF.
func (a *API) XML(ctx context.Context, i *invoice.Invoice) ([]byte, error) {
	b, err := a.get(ctx, folder(i)+url.PathEscape(i.Archive.Ref)+"/download_xml.json", nil)
	if err == nil && !strings.Contains(string(b[:min(len(b), 2000)]), "<") {
		return nil, errors.New("inFakt nie podał XML-a")
	}
	return b, err
}
