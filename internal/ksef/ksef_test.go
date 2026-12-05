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
