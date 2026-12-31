package office

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/zalando/go-keyring"

	"faktury/internal/invoice"
	"faktury/internal/ksef"
	"faktury/internal/nbp"
	"faktury/internal/store"
)

// fake is a KSeF that fails on demand.
type fake struct {
	sendErr error // of Send
	arrives bool  // although Send failed
	waitErr error
	refuse  string
	got     map[string][]byte
	inbox   []ksef.Received // invoices the company got
	asked   []time.Time     // since when Received was asked
}

func (f *fake) Received(_ context.Context, since, _ time.Time) ([]ksef.Received, error) {
	f.asked = append(f.asked, since)
	var all []ksef.Received
	for _, r := range f.inbox {
		if t, _ := time.Parse(time.RFC3339, r.Stored); !t.Before(since) {
			all = append(all, r)
		}
	}
	return all, nil
}
func (f *fake) InvoiceXML(_ context.Context, n string) ([]byte, error) {
	return []byte("<Faktura>" + n + "</Faktura>"), nil
}

func (f *fake) Login(context.Context) error { return nil }
func (f *fake) Open(context.Context) (*ksef.Session, error) {
	return &ksef.Session{Reference: "S"}, nil
}
func (f *fake) Send(_ context.Context, s *ksef.Session, xml []byte) (string, error) {
	if f.sendErr == nil || f.arrives {
		f.got = map[string][]byte{"R": xml}
	}
	return "R", f.sendErr
}
func (f *fake) Close(context.Context, string) error { return nil }
func (f *fake) Find(_ context.Context, _ string, xml []byte) (string, error) {
	if string(f.got["R"]) == string(xml) {
		return "R", nil
	}
	return "", nil
}
func (f *fake) Wait(context.Context, string, string) (*ksef.Result, error) {
	if f.waitErr != nil {
		return nil, f.waitErr
	}
	return &ksef.Result{Accepted: f.refuse == "", KSeFNumber: "K", Reason: f.refuse}, nil
}
func (f *fake) UPO(context.Context, string, string) ([]byte, error) { return []byte("<UPO/>"), nil }

func setup(t *testing.T) (*Office, *fake, *invoice.Invoice) {
	keyring.MockInit()
	s, err := store.Open(filepath.Join(t.TempDir(), "x", "f.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	o, f := New(s), &fake{}
	o.Now = func() time.Time { return time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC) }
	o.connect = func(*invoice.Company, *ksef.Credentials) gateway { return f }
	o.rate = func(_ context.Context, currency, day string) (*nbp.Rate, error) {
		return &nbp.Rate{Value: "4.25", Date: "2026-12-04", Table: day}, nil
	}
	c, err := o.AddTestCompany(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	inv := &invoice.Invoice{CompanyID: c.ID, Kind: invoice.Regular, Currency: "PLN", PaymentForm: "6",
		Buyer: invoice.Client{Name: "K", IDKind: invoice.IDNone, Country: "PL", Address1: "A"},
		Lines: []invoice.Line{{Name: "U", Quantity: "1", Unit: "szt.", Price: "100", Rate: "23"}}}
	if err := o.SaveDraft(inv); err != nil {
		t.Fatal(err)
	}
	return o, f, inv
}

func send(t *testing.T, o *Office, inv *invoice.Invoice) (*invoice.Invoice, error) {
	t.Helper()
	n, err := o.SuggestNumber(inv)
	if err != nil {
		t.Fatal(err)
	}
	_, err = o.Send(context.Background(), inv.ID, n)
	got, e := o.Invoice(inv.ID) // what is in the database counts
	if e != nil {
		t.Fatal(e)
	}
	return got, err
}

func TestSendAndCorrect(t *testing.T) {
	o, _, inv := setup(t)
	got, err := send(t, o, inv)
	if err != nil || got.Status != invoice.Accepted || got.Number != "FV/1/12/2026" || len(got.XML) == 0 || len(got.UPO) == 0 {
		t.Fatal(err, got)
	}
	if err := o.SaveDraft(inv); !errors.Is(err, store.ErrNotDraft) {
		t.Error("an old window overwrote a sent invoice:", err)
	}
	if o.DeleteDraft(inv.ID) == nil {
		t.Error("a sent invoice was deleted")
	}
	k, err := o.Correct(got)
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := o.Correct(got); again.ID != k.ID {
		t.Error("two corrections at once")
	}
	k.Lines[0].Price, k.Corrected.Reason = "90", "Rabat"
	if err := o.SaveDraft(k); err != nil {
		t.Fatal(err)
	}
	done, err := send(t, o, k)
	if err != nil || done.Number != "KOR/1/12/2026" {
		t.Fatal(err, done)
	}
	next, err := o.Correct(got) // from the original, but it follows the first correction
	if err != nil || next.Corrected.Lines[0].Price != "90" || next.Corrected.Number != "FV/1/12/2026" {
		t.Error(err, next)
	}
}

func TestRefused(t *testing.T) {
	o, f, inv := setup(t)
	f.refuse = "zła"
	got, err := send(t, o, inv)
	if err == nil || got.Status != invoice.Draft || got.Number != "" || got.Delivery.Error != "zła" {
		t.Fatal(err, got)
	}
	f.refuse = ""
	if got, err = send(t, o, inv); err != nil || got.Number != "FV/1/12/2026" {
		t.Error("the number wasn't free:", err, got.Number)
	}
}

func TestLostConnection(t *testing.T) {
	for _, arrives := range []bool{true, false} {
		o, f, inv := setup(t)
		f.sendErr, f.arrives = errors.New("timeout"), arrives
		got, err := send(t, o, inv)
		if err == nil || got.Status != invoice.Sending {
			t.Fatal(err, got.Status)
		}
		if _, err := send(t, o, inv); !errors.Is(err, store.ErrNotDraft) {
			t.Error("sent twice:", err)
		}
		if _, err = o.Check(context.Background(), inv.ID); err != nil {
			t.Error(err)
		}
		got, _ = o.Invoice(inv.ID)
		if want := map[bool]invoice.Status{true: invoice.Accepted, false: invoice.Draft}[arrives]; got.Status != want {
			t.Error(arrives, got.Status)
		}
	}
}

func TestSlowVerdict(t *testing.T) {
	o, f, inv := setup(t)
	f.waitErr = context.DeadlineExceeded
	if got, err := send(t, o, inv); err == nil || got.Status != invoice.Sending || got.Delivery.Reference != "R" {
		t.Fatal(err, got)
	}
	f.waitErr = nil
	if l, _ := o.Unfinished(); len(l) != 1 {
		t.Error(l)
	}
	if got, err := o.Check(context.Background(), inv.ID); err != nil || got.Status != invoice.Accepted {
		t.Error(err, got)
	}
}

func TestRateDay(t *testing.T) {
	o, _, inv := setup(t)
	inv.Currency, inv.SaleDate = "EUR", "2026-11-30"
	o.SaveDraft(inv)
	if got, err := send(t, o, inv); err != nil || got.RateTable != "2026-11-30" || got.RateNBP != "4.25" {
		t.Error(err, got)
	}
}

func TestTemplates(t *testing.T) {
	o, _, inv := setup(t)
	if err := o.SaveTemplate(&invoice.Template{CompanyID: inv.CompanyID, Name: "T", Day: 1, LastRun: "2026-11", Invoice: *inv}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []int{1, 0} {
		if n, err := o.RunTemplates(); n != want || err != nil {
			t.Error(n, err)
		}
	}
	if l, _ := o.Invoices(inv.CompanyID); len(l) != 2 {
		t.Error(len(l))
	}
}

func TestDraftNumbers(t *testing.T) {
	o, _, first := setup(t)
	second := first.Copy()
	second.CompanyID = first.CompanyID
	if err := o.SaveDraft(second); err != nil {
		t.Fatal(err)
	}
	fresh := first.Copy()
	fresh.CompanyID = first.CompanyID
	got, err := o.DraftNumbers(first.CompanyID, fresh)
	if err != nil || got[first.ID] != "FV/1/12/2026" || got[second.ID] != "FV/2/12/2026" || got[0] != "FV/3/12/2026" {
		t.Fatal(got, err)
	}
	if _, err := send(t, o, second); err != nil { // the second goes first: it takes FV/1
		t.Fatal(err)
	}
	got, _ = o.DraftNumbers(first.CompanyID, nil)
	if len(got) != 1 || got[first.ID] != "FV/2/12/2026" {
		t.Error(got)
	}
}
