package store

import (
	"errors"
	"path/filepath"
	"testing"

	"faktury/internal/invoice"
)

func TestUndo(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "f.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ok := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	undo := func(want string) {
		t.Helper()
		if got, err := s.Undo(); err != nil || got != want {
			t.Fatalf("%q %v, want %q", got, err, want)
		}
	}
	c := &invoice.Company{Name: "A", NIP: "1", Env: invoice.Test}
	k := &invoice.Client{Name: "K"}
	ok(s.SaveCompany(c))
	ok(s.SaveClient(k))
	if s.Last() != "" {
		t.Error("something outside of a step was recorded")
	}

	// A deleted client comes back, also to its products.
	p := &invoice.Product{Name: "P", Clients: []int64{k.ID}}
	ok(s.SaveProduct(p))
	ok(s.Record("client", func() error { return s.DeleteClient(k.ID) }))
	undo("client")
	if l, _ := s.Clients(); len(l) != 1 || l[0].ID != k.ID {
		t.Error("the client is not back")
	}
	if l, _ := s.Products(); len(l[0].Clients) != 1 {
		t.Error("the product is not the client's again")
	}

	// A company comes back with its invoices and their files.
	sent := &invoice.Invoice{CompanyID: c.ID}
	ok(s.SaveDraft(sent))
	sent.Status, sent.Number, sent.XML = invoice.Accepted, "1", []byte("<x/>")
	ok(s.Advance(sent, invoice.Draft))
	undone := false
	ok(s.Record("company", func() error {
		s.OnUndo(func() error { undone = true; return nil })
		return s.DeleteCompany(c)
	}))
	if _, err := s.Invoice(sent.ID); err == nil {
		t.Fatal("not deleted")
	}
	undo("company")
	if i, err := s.Invoice(sent.ID); err != nil || string(i.XML) != "<x/>" || i.Status != invoice.Accepted || !undone {
		t.Error("the company's invoice is not back:", err)
	}

	// Typing is one step until Seal.
	d := &invoice.Invoice{CompanyID: c.ID, Notes: "0"}
	ok(s.SaveDraft(d))
	for _, n := range []string{"1", "2"} {
		d.Notes = n
		ok(s.RecordEdit("edit", func() error { return s.SaveDraft(d) }))
	}
	s.Seal()
	d.Notes = "3"
	ok(s.RecordEdit("edit 2", func() error { return s.SaveDraft(d) }))
	undo("edit 2")
	if i, _ := s.Invoice(d.ID); i.Notes != "2" {
		t.Error(i.Notes)
	}
	undo("edit")
	if i, _ := s.Invoice(d.ID); i.Notes != "0" {
		t.Error(i.Notes)
	}

	// Nothing brings a sent invoice back to a draft.
	d.Notes = "4"
	ok(s.RecordEdit("edit", func() error { return s.SaveDraft(d) }))
	d.Status, d.Number = invoice.Sending, "2"
	ok(s.Advance(d, invoice.Draft))
	if _, err := s.Undo(); !errors.Is(err, ErrChanged) || s.Last() != "" {
		t.Error("undid a sent invoice:", err)
	}
	if i, _ := s.Invoice(d.ID); i.Status != invoice.Sending {
		t.Error(i.Status)
	}

	// The archive changes nothing else, and can be undone for a sent invoice too.
	ok(s.Record("hide", func() error { return s.Hide(Invoices, sent.ID, true) }))
	if i, _ := s.Invoice(sent.ID); !i.Hidden || i.Status != invoice.Accepted || string(i.XML) != "<x/>" {
		t.Errorf("%+v", i)
	}
	undo("hide")
	if i, _ := s.Invoice(sent.ID); i.Hidden || i.Status != invoice.Accepted {
		t.Errorf("%+v", i)
	}

	// A step that failed half way can be undone, and a new company with newer invoices not.
	b := &invoice.Company{Name: "B", NIP: "2"}
	if err := s.Record("half", func() error { ok(s.SaveCompany(b)); return errors.New("x") }); err == nil {
		t.Error("the error is lost")
	}
	extra := &invoice.Invoice{CompanyID: b.ID}
	ok(s.SaveDraft(extra))
	if _, err := s.Undo(); !errors.Is(err, ErrChanged) {
		t.Error("a company with an invoice went away:", err)
	}
	if l, _ := s.Companies(); len(l) != 2 {
		t.Error(len(l))
	}
}
