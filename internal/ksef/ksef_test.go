package ksef

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/youmark/pkcs8"

	"faktury/internal/invoice"
)

func TestLink(t *testing.T) {
	got := Link(invoice.Test, "1111111111", "2026-02-01", []byte("x"))
	if got != "https://qr-test.ksef.mf.gov.pl/invoice/1111111111/01-02-2026/LXEWQrcmsEQBYnyp-6wy9chTD7GQPMTbAiWHF5IaSIE" {
		t.Error(got)
	}
}

func TestReadCertificate(t *testing.T) {
	c, err := TestCertificate("5265877635", "Firma")
	if err != nil {
		t.Fatal(err)
	}
	_, key, err := c.pair()
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := pkcs8.MarshalPrivateKey(key, []byte("hasło"), nil)
	if err != nil {
		t.Fatal(err)
	}
	crt := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Cert})
	file := pem.EncodeToMemory(&pem.Block{Type: "ENCRYPTED PRIVATE KEY", Bytes: sealed})
	got, err := ReadCertificate(crt, file, "hasło")
	if err != nil || string(got.Key) != string(c.Key) {
		t.Error(err)
	}
	if _, err := ReadCertificate(crt, file, "złe"); err == nil {
		t.Error("a wrong password passed")
	}
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	der, _ := x509.MarshalPKCS8PrivateKey(other)
	if _, err := ReadCertificate(crt, der, ""); err == nil {
		t.Error("another key passed")
	}
}

// TestLive sends invented invoices to KSeF's test environment: KSEF_LIVE=1 go test ./internal/ksef -run Live -v
func TestLive(t *testing.T) {
	if os.Getenv("KSEF_LIVE") == "" {
		t.Skip("KSEF_LIVE is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	nip := invoice.RandomNIP()
	creds, err := TestCertificate(nip, "Firma Testowa")
	if err != nil {
		t.Fatal(err)
	}
	c := New(invoice.Test, nip, creds)
	if err := c.Login(ctx); err != nil {
		t.Fatal(err)
	}
	t.Log("logged in as", nip)

	now := time.Now()
	send := func(inv *invoice.Invoice, number string) *Result {
		t.Helper()
		inv.Number, inv.IssueDate = number, now.Format(time.DateOnly)
		inv.Seller = invoice.Company{Name: "Firma Testowa", NIP: nip, Address1: "ul. Testowa 1, 00-001 Warszawa"}
		if err := inv.Check(inv.IssueDate); err != nil {
			t.Fatal(err)
		}
		xml, err := inv.BuildXML(now)
		if err != nil {
			t.Fatal(err)
		}
		s, err := c.Open(ctx)
		if err != nil {
			t.Fatal(err)
		}
		ref, err := s.Send(ctx, xml)
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Close(ctx, s.Reference); err != nil {
			t.Error("close:", err)
		}
		if found, err := c.Find(ctx, s.Reference, xml); found != ref || err != nil {
			t.Error("find:", found, err)
		}
		if found, err := c.Find(ctx, s.Reference, []byte("other")); found != "" || err != nil {
			t.Error("find other:", found, err)
		}
		r, err := c.Wait(ctx, s.Reference, ref)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s: %+v", number, *r)
		if r.Accepted {
			inv.ID, inv.Delivery.KSeFNumber = 1, r.KSeFNumber
			upo, err := c.UPO(ctx, s.Reference, ref)
			if err != nil || !strings.Contains(string(upo), r.KSeFNumber) {
				t.Error("UPO:", err, string(upo))
			}
			t.Log(Link(invoice.Test, nip, inv.IssueDate, xml))
		}
		return r
	}
	// office.Check counts on these answers after a broken connection.
	lost, err := c.Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"empty", "closed"} {
		err := c.Close(ctx, lost.Reference)
		var answered *Error
		if err != nil && (!errors.As(err, &answered) || answered.HTTP != 400) {
			t.Errorf("close %s: %#v", state, err)
		}
		t.Log("closing a session that is", state, "gives", err)
		if found, err := c.Find(ctx, lost.Reference, []byte("lost")); found != "" || err != nil {
			t.Error("find lost:", found, err)
		}
	}

	inv := &invoice.Invoice{Kind: invoice.Regular, Currency: "PLN", PaymentForm: "6", PaymentDays: 14,
		Buyer: invoice.Client{Name: "Nabywca Testowy", IDKind: invoice.IDNIP, TaxID: invoice.RandomNIP(), Country: "PL", Address1: "ul. Próbna 2"},
		Lines: []invoice.Line{{Name: "Usługa testowa", Quantity: "2", Unit: "godz.", Price: "100", Rate: "23"}}}
	if !send(inv, "FV/1").Accepted {
		t.Fatal("refused")
	}
	kor := inv.Correct()
	kor.Corrected.Reason = "Błędna ilość"
	kor.Lines[0].Quantity = "1"
	if !send(kor, "KOR/1").Accepted {
		t.Error("the correction was refused")
	}
	eu := inv.Copy()
	eu.Currency = "EUR"
	eu.Buyer = invoice.Client{Name: "Testkunde GmbH", IDKind: invoice.IDEU, TaxID: "123456789", Country: "DE", Address1: "Teststr. 1"}
	eu.Lines[0].Rate = "np II"
	eu.RateNBP = "4.2345" // given without VAT too, as inFakt does
	if !send(eu, "FV/2").Accepted {
		t.Error("the EU invoice was refused")
	}
	if send(inv.Copy(), "FV/1").Accepted {
		t.Error("a duplicate was accepted")
	}

	// The same company with a token.
	var made struct {
		ReferenceNumber string `json:"referenceNumber"`
		Token           string `json:"token"`
	}
	err = c.authed(ctx, "POST", "/tokens", map[string]any{"permissions": []string{"InvoiceWrite"}, "description": "Token testowy"}, &made)
	if err != nil {
		t.Fatal(err)
	}
	for range 30 {
		var a struct {
			Status string `json:"status"`
		}
		if err := c.authed(ctx, "GET", "/tokens/"+made.ReferenceNumber, nil, &a); err != nil {
			t.Fatal(err)
		}
		if a.Status == "Active" {
			break
		}
		sleep(ctx, time.Second)
	}
	if err := New(invoice.Test, nip, &Credentials{Token: made.Token}).Login(ctx); err != nil {
		t.Error("token:", err)
	}
	if err := New(invoice.Test, nip, &Credentials{Token: "bad"}).Login(ctx); err == nil {
		t.Error("a bad token passed")
	} else {
		t.Log(err)
	}
}

// TestLiveReceived sends an invented invoice from one test company to another, then checks that
// both get from KSeF the very XML that was sent, and that the buyer's list says the same as the
// invoice: KSEF_LIVE=1 go test ./internal/ksef -run LiveReceived -v
func TestLiveReceived(t *testing.T) {
	if os.Getenv("KSEF_LIVE") == "" {
		t.Skip("KSEF_LIVE is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	login := func(name string) (*Client, string) {
		nip := invoice.RandomNIP()
		creds, err := TestCertificate(nip, name)
		if err != nil {
			t.Fatal(err)
		}
		c := New(invoice.Test, nip, creds)
		if err := c.Login(ctx); err != nil {
			t.Fatal(err)
		}
		return c, nip
	}
	seller, sellerNIP := login("Sprzedawca Testowy")
	buyer, buyerNIP := login("Nabywca Testowy")
	t.Log("seller", sellerNIP, "buyer", buyerNIP)

	since := time.Now().Add(-time.Minute)
	inv := &invoice.Invoice{Kind: invoice.Regular, Currency: "PLN", PaymentForm: "6", PaymentDays: 14,
		Number: "FV/7/12/2026", IssueDate: time.Now().Format(time.DateOnly),
		Seller: invoice.Company{Name: "Sprzedawca Testowy", NIP: sellerNIP, Address1: "ul. Testowa 1", Address2: "00-001 Warszawa",
			Accounts: []invoice.Account{{Currency: "PLN", Number: "61109010140000071219812874", Bank: "Bank Testowy"}}},
		Buyer: invoice.Client{Name: "Nabywca Testowy", IDKind: invoice.IDNIP, TaxID: buyerNIP, Country: "PL", Address1: "ul. Próbna 2"},
		Lines: []invoice.Line{{Name: "Usługa testowa", Quantity: "2.5", Unit: "godz.", Price: "150", Rate: "23", PKWiU: "62.01.11"},
			{Name: "Książka", Quantity: "1", Unit: "szt.", Price: "39.99", Rate: "5"}},
		Notes: "Uwagi testowe & <znaki>\n" + strings.Repeat("Długa linia uwag. ", 20)}
	if err := inv.Check(inv.IssueDate); err != nil {
		t.Fatal(err)
	}
	sent, err := inv.BuildXML(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	s, err := seller.Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ref, err := s.Send(ctx, sent)
	if err != nil {
		t.Fatal(err)
	}
	seller.Close(ctx, s.Reference)
	r, err := seller.Wait(ctx, s.Reference, ref)
	if err != nil || !r.Accepted {
		t.Fatalf("%+v %v", r, err)
	}
	t.Log("accepted as", r.KSeFNumber)

	// the buyer's list, which may take a moment to have it
	var found *Received
	for found == nil && ctx.Err() == nil {
		all, err := buyer.Received(ctx, since, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		for i := range all {
			if all[i].KSeFNumber == r.KSeFNumber {
				found = &all[i]
			}
		}
		if found == nil {
			sleep(ctx, 5*time.Second)
		}
	}
	if found == nil {
		t.Fatal("the buyer's list has not got it")
	}
	t.Logf("%+v", *found)
	total := inv.Totals()
	money := func(a invoice.Amount) float64 { return float64(a) / 100 }
	if found.Number != inv.Number || found.IssueDate != inv.IssueDate || found.Seller.NIP != sellerNIP || found.Currency != "PLN" ||
		found.Net != money(total.Net) || found.VAT != money(total.VAT) || found.Gross != money(total.Gross) || found.Type != "Vat" {
		t.Errorf("the list says %+v, the invoice: net %s, VAT %s, gross %s", *found, total.Net, total.VAT, total.Gross)
	}

	for who, c := range map[string]*Client{"seller": seller, "buyer": buyer} {
		got, err := c.InvoiceXML(ctx, r.KSeFNumber)
		for tries := 0; err != nil && strings.Contains(err.Error(), "nie jest jeszcze dostępna") && tries < 24; tries++ {
			sleep(ctx, 5*time.Second) // KSeF has it a moment after it took it
			got, err = c.InvoiceXML(ctx, r.KSeFNumber)
		}
		switch {
		case err != nil:
			t.Errorf("%s: %v", who, err)
		case string(got) != string(sent):
			t.Errorf("%s gets other XML than was sent:\n%s\n---\n%s", who, sent, got)
		default:
			t.Log(who, "gets the XML that was sent")
		}
	}

	// what the app reads from a received invoice
	read, err := invoice.ReadReceived(sent)
	if err != nil {
		t.Fatal(err)
	}
	if read.Fa.Number != inv.Number || read.Seller.NIP != sellerNIP || read.Fa.Gross != total.Gross.String() || len(read.Fa.Lines) != 2 ||
		len(read.Fa.Payment.Due) != 1 || read.Fa.Payment.Due[0] != inv.DueDate() || len(read.Fa.Payment.Accounts) != 1 {
		t.Errorf("read %+v", read)
	}
}
