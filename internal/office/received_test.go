package office

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"faktury/internal/invoice"
	"faktury/internal/ksef"
)

func TestReceived(t *testing.T) {
	o, f, inv := setup(t)
	c, err := o.Company(inv.CompanyID)
	if err != nil {
		t.Fatal(err)
	}
	got := func(n, issued, stored string) ksef.Received {
		r := ksef.Received{KSeFNumber: n, Number: "FV " + n, IssueDate: issued, Stored: stored, Gross: 123, Currency: "PLN"}
		r.Seller.Name, r.Seller.NIP = "Dostawca", "1111111111"
		return r
	}
	f.inbox = []ksef.Received{got("A", "2026-11-02", "2026-11-02T10:00:00+00:00"), got("B", "2026-11-20", "2026-11-20T10:00:00+00:00")}
	ctx := context.Background()
	if n, err := o.FetchReceived(ctx, c); err != nil || n != 2 {
		t.Fatal(n, err)
	}
	f.inbox = append(f.inbox, got("C", "2026-12-01", "2026-12-01T10:00:00+00:00"))
	if n, err := o.FetchReceived(ctx, c); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if last := f.asked[len(f.asked)-1].Format("2006-01-02T15:04"); last != "2026-11-20T09:59" {
		t.Error("asked again since", last)
	}
	all, err := o.Received(c.ID)
	if err != nil || len(all) != 3 || all[0].KSeFNumber != "C" || all[2].Seller.Name != "Dostawca" {
		t.Fatalf("%v %+v", err, all)
	}
	x, err := o.ReceivedXML(ctx, c, "B")
	if err != nil || string(x) != "<Faktura>B</Faktura>" {
		t.Fatal(string(x), err)
	}
	if x, _ := o.Store.ReceivedXML(c.ID, "B"); x == nil {
		t.Error("the XML is not kept")
	}
	if n, err := o.FetchReceivedXML(ctx, c); err != nil || n != 2 { // A and C
		t.Error("XML fetched:", n, err)
	}
	if err := o.MarkPaid(c.ID, "A", true); err != nil {
		t.Fatal(err)
	}
	all, _ = o.Received(c.ID)
	if all[2].KSeFNumber != "A" || all[2].Paid != "2026-12-05" || all[0].Paid != "" {
		t.Errorf("paid: %q %q", all[2].Paid, all[0].Paid)
	}
	o.MarkPaid(c.ID, "A", false)
	if all, _ = o.Received(c.ID); all[2].Paid != "" {
		t.Error("still paid")
	}
}

func TestKSeFState(t *testing.T) {
	o, _, inv := setup(t)
	c, _ := o.Company(inv.CompanyID)
	if s, _ := o.KSeFState(c); s != Connected {
		t.Error("after adding:", s)
	}
	o.note(c, fmt.Errorf("x: %w", ksef.ErrLogin))
	if s, why := o.KSeFState(c); s != Refused || why == "" {
		t.Error("after a refused login:", s, why)
	}
	o.note(c, errors.New("brak połączenia z KSeF"))
	if s, _ := o.KSeFState(c); s != Refused {
		t.Error("no connection is not a refused access:", s)
	}
	o.note(c, nil)
	if s, _ := o.KSeFState(c); s != Connected {
		t.Error("after a success:", s)
	}
	other := &invoice.Company{ID: 999}
	if s, _ := o.KSeFState(other); s != NoAccess {
		t.Error("without access:", s)
	}
}
