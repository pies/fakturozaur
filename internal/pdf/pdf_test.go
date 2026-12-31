package pdf

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"faktury/internal/invoice"
)

// TestRender draws the kinds of invoices. With PDF_OUT=folder it keeps them to look at.
func TestRender(t *testing.T) {
	c := &invoice.Company{Env: invoice.Test, Name: "Żółta Łódź Jan Próbny", NIP: "5265877635", Address1: "ul. Świętojańska 1/2", Address2: "00-001 Warszawa", Email: "biuro@example.com",
		Accounts: []invoice.Account{{Currency: "PLN", Number: "61109010140000071219812874", Bank: "Bank Testowy"}, {Currency: "EUR", Number: "PL61109010140000071219812874", SWIFT: "WBKPPLPP"}}}
	pl := invoice.Client{Name: "Klient Testowy sp. z o.o.", IDKind: invoice.IDNIP, TaxID: "1111111111", Country: "PL", Address1: "ul. Długa 2", Address2: "30-002 Kraków"}
	de := invoice.Client{Name: "Testkunde GmbH", IDKind: invoice.IDEU, TaxID: "123456789", Country: "DE", Address1: "Hauptstraße 1", Address2: "10115 Berlin"}
	accept := func(i *invoice.Invoice, n string) *invoice.Invoice {
		i.ID, i.Status, i.Number, i.IssueDate, i.Seller = 1, invoice.Accepted, n, "2026-12-05", *c
		i.Delivery.KSeFNumber, i.XML = "5265877635-20261205-0100001AF629-AF", []byte("x")
		return i
	}
	home := accept(&invoice.Invoice{Kind: invoice.Regular, Buyer: pl, Currency: "PLN", PaymentForm: "6", PaymentDays: 14, SplitPayment: true, Notes: "Dziękujemy za współpracę.",
		Lines: []invoice.Line{{Name: "Projekt i wykonanie strony internetowej wraz z konfiguracją serwera, szkoleniem oraz roczną opieką techniczną", Quantity: "12.5", Unit: "godz.", Price: "1234.5", Rate: "23"},
			{Name: "Książka", Quantity: "3", Unit: "szt.", Price: "29.9", Rate: "5"}}}, "FV/1/12/2026")
	abroad := accept(&invoice.Invoice{Kind: invoice.Regular, Buyer: de, Currency: "EUR", PaymentForm: "6", PaymentDays: 30, SaleDate: "2026-11-30",
		Lines: []invoice.Line{{Name: "Software development", Quantity: "160", Unit: "h", Price: "50", Rate: "np II"}}}, "FV/2/12/2026")
	kor := home.Correct()
	kor.Corrected.Reason, kor.Lines[0].Quantity, kor.Buyer.Address1 = "Błędna liczba godzin", "10", "ul. Krótka 3"
	kor = accept(kor, "KOR/1/12/2026")
	long := home.Copy()
	for i := range 60 {
		long.Lines = append(long.Lines, invoice.Line{Name: fmt.Sprint("Pozycja ", i), Quantity: "1", Unit: "szt.", Price: "1", Rate: "23"})
	}
	long.Notes = strings.Repeat("Długie uwagi do faktury. ", 60)
	vat := abroad.Copy()
	vat.Buyer, vat.Lines[0].Rate, vat.RateNBP, vat.RateDate, vat.RateTable = pl, "23", "4.449", "2026-12-04", "236/A/NBP/2026"
	abroad.Language, kor.Language = "pl+en", "pl+en"
	vat.Language = "en"
	draft := abroad.Copy() // a preview: no number nor date yet
	draft.Language, draft.SaleDate, draft.Seller = "pl+en", "2026-11-30", *c
	draft.Lines[0].PKWiU = "62.01.11"
	usd := abroad.Copy()
	usd.Currency, usd.Lines[0].Rate, usd.RateNBP, usd.RateDate, usd.RateTable = "USD", "np I", "3.6512", "2026-12-04", "236/A/NBP/2026"
	for name, i := range map[string]*invoice.Invoice{"home": home, "abroad": abroad, "kor": kor, "long": long, "vat": accept(vat, "FV/3/12/2026"),
		"draft": draft, "usd": accept(usd, "FV/4/12/2026")} {
		b, err := Render(i, c)
		if err != nil || len(b) < 1000 {
			t.Error(name, err)
		}
		if dir := os.Getenv("PDF_OUT"); dir != "" {
			os.WriteFile(filepath.Join(dir, name+".pdf"), b, 0o644)
		}
	}
}
