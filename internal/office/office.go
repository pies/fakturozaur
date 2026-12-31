// Package office does the work with invoices: numbers, sending, corrections and templates.
package office

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/zalando/go-keyring"

	"faktury/internal/invoice"
	"faktury/internal/ksef"
	"faktury/internal/nbp"
	"faktury/internal/prices"
	"faktury/internal/store"
)

const keyringService = "local.pies.Faktury"

// Office works on the store.
type Office struct {
	*store.Store
	Now     func() time.Time
	connect func(*invoice.Company, *ksef.Credentials) gateway
	rate    func(ctx context.Context, currency, day string) (*nbp.Rate, error)
	rates   func(ctx context.Context, currency, from, to string) ([]nbp.Rate, error) // for statistics
	ratesMu sync.Mutex
	prices  func(ctx context.Context, place, since string) (map[string]float64, error)

	mu      sync.Mutex // one sending or check at a time
	clients map[int64]gateway
}

// gateway is what is needed of KSeF.
type gateway interface {
	Login(context.Context) error
	Open(context.Context) (*ksef.Session, error)
	Send(ctx context.Context, s *ksef.Session, xml []byte) (string, error)
	Close(ctx context.Context, session string) error
	Find(ctx context.Context, session string, xml []byte) (string, error)
	Wait(ctx context.Context, session, reference string) (*ksef.Result, error)
	UPO(ctx context.Context, session, reference string) ([]byte, error)
	Received(ctx context.Context, since, now time.Time) ([]ksef.Received, error)
	InvoiceXML(ctx context.Context, ksefNumber string) ([]byte, error)
}

type real struct{ *ksef.Client }

func (real) Send(ctx context.Context, s *ksef.Session, xml []byte) (string, error) {
	return s.Send(ctx, xml)
}

// New works on this store.
func New(s *store.Store) *Office {
	warsaw, err := time.LoadLocation("Europe/Warsaw")
	if err != nil {
		warsaw = time.Local
	}
	return &Office{Store: s, rate: nbp.Before, rates: nbp.Range, prices: prices.Index, clients: map[int64]gateway{},
		Now:     func() time.Time { return time.Now().In(warsaw) },
		connect: func(c *invoice.Company, cr *ksef.Credentials) gateway { return real{ksef.New(c.Env, c.NIP, cr)} }}
}

// Credentials are the company's, from the system keyring; nil if there are none.
func (o *Office) Credentials(c *invoice.Company) (*ksef.Credentials, error) {
	s, err := readSecret(strconv.FormatInt(c.ID, 10))
	if errors.Is(err, keyring.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("pęk kluczy systemu: %w", err)
	}
	var cr ksef.Credentials
	if err := json.Unmarshal([]byte(s), &cr); err != nil {
		return nil, err
	}
	return &cr, nil
}

// SetCredentials checks in KSeF that the credentials work, and keeps them.
func (o *Office) SetCredentials(ctx context.Context, c *invoice.Company, cr *ksef.Credentials) error {
	g := o.connect(c, cr)
	if err := g.Login(ctx); err != nil {
		return err
	}
	data, err := json.Marshal(cr)
	if err != nil {
		return err
	}
	if err := o.rememberKey(c.ID); err != nil {
		return err
	}
	if err := writeSecret(strconv.FormatInt(c.ID, 10), string(data)); err != nil {
		return fmt.Errorf("pęk kluczy systemu: %w", err)
	}
	o.note(c, nil)
	o.mu.Lock()
	defer o.mu.Unlock()
	o.clients[c.ID] = g
	return nil
}

// rememberKey makes Undo put a company's credentials back as they are now.
func (o *Office) rememberKey(company int64) error {
	user := strconv.FormatInt(company, 10)
	old, err := readSecret(user)
	none := errors.Is(err, keyring.ErrNotFound)
	if err != nil && !none {
		return fmt.Errorf("pęk kluczy systemu: %w", err)
	}
	o.OnUndo(func() error {
		o.mu.Lock()
		delete(o.clients, company)
		o.mu.Unlock()
		if none {
			err = deleteSecret(user)
			if errors.Is(err, keyring.ErrNotFound) {
				err = nil
			}
		} else {
			err = writeSecret(user, old)
		}
		if err != nil {
			return fmt.Errorf("pęk kluczy systemu: %w", err)
		}
		return nil
	})
	return nil
}

// RemoveCompany deletes a company and its credentials.
func (o *Office) RemoveCompany(c *invoice.Company) error {
	if err := o.rememberKey(c.ID); err != nil {
		return err
	}
	if err := o.DeleteCompany(c); err != nil {
		return err
	}
	o.mu.Lock()
	delete(o.clients, c.ID)
	o.mu.Unlock()
	if err := deleteSecret(strconv.FormatInt(c.ID, 10)); err != nil && !errors.Is(err, keyring.ErrNotFound) {
		return fmt.Errorf("pęk kluczy systemu: %w", err)
	}
	return nil
}

// AddTestCompany makes an invented company that can send to KSeF's test environment.
func (o *Office) AddTestCompany(ctx context.Context) (*invoice.Company, error) {
	nip := invoice.RandomNIP()
	c := &invoice.Company{Env: invoice.Test, Name: "Firma Testowa " + nip[6:], NIP: nip, Address1: "ul. Testowa 1", Address2: "00-001 Warszawa",
		NumberFormat: invoice.DefaultFormat, CorrectionFormat: invoice.DefaultCorrectionFormat, DefaultRate: "23", PaymentDays: 14}
	cr, err := ksef.TestCertificate(nip, c.Name)
	if err != nil {
		return nil, err
	}
	if err := o.SaveCompany(c); err != nil {
		return nil, err
	}
	if err := o.SetCredentials(ctx, c, cr); err != nil {
		o.DeleteCompany(c)
		return nil, err
	}
	return c, nil
}

func (o *Office) gateway(c *invoice.Company) (gateway, error) {
	if g := o.clients[c.ID]; g != nil {
		return g, nil
	}
	cr, err := o.Credentials(c)
	if err != nil {
		return nil, err
	}
	if cr == nil {
		return nil, errors.New("firma nie ma jeszcze dostępu do KSeF: ustaw go w danych firmy")
	}
	g := o.connect(c, cr)
	o.clients[c.ID] = g
	return g, nil
}

// UpdateClient saves a client, and changes it in drafts and templates too. Corrections keep
// the buyer that was chosen for them.
func (o *Office) UpdateClient(c *invoice.Client) error {
	if err := c.Check(); err != nil {
		return err
	}
	known := c.ID != 0
	if err := o.SaveClient(c); err != nil || !known {
		return err
	}
	companies, err := o.Companies()
	if err != nil {
		return err
	}
	for _, f := range companies {
		all, err := o.Invoices(f.ID)
		if err != nil {
			return err
		}
		for _, i := range all {
			if i.Status == invoice.Draft && i.Corrected == nil && i.Buyer.ID == c.ID {
				i.Buyer = *c
				if err := o.SaveDraft(i); err != nil {
					return err
				}
			}
		}
	}
	templates, err := o.Templates(0)
	if err != nil {
		return err
	}
	for _, t := range templates {
		if t.Invoice.Buyer.ID == c.ID {
			t.Invoice.Buyer = *c
			if err := o.SaveTemplate(t); err != nil {
				return err
			}
		}
	}
	return nil
}

// SuggestNumber is the next free number for a draft.
func (o *Office) SuggestNumber(inv *invoice.Invoice) (string, error) {
	c, err := o.Company(inv.CompanyID)
	if err != nil {
		return "", err
	}
	all, err := o.Invoices(c.ID)
	if err != nil {
		return "", err
	}
	var used []string
	for _, i := range all {
		used = append(used, i.Number)
	}
	return invoice.NextNumber(c.Format(inv.Kind), o.Now(), used), nil
}

// DraftNumbers foretells the numbers of a company's drafts, if they were sent today, the oldest
// first, after any that were sent. A new draft (ID 0), if given, comes last.
func (o *Office) DraftNumbers(companyID int64, more *invoice.Invoice) (map[int64]string, error) {
	c, err := o.Company(companyID)
	if err != nil {
		return nil, err
	}
	all, err := o.Invoices(c.ID)
	if err != nil {
		return nil, err
	}
	var used []string
	var drafts []*invoice.Invoice
	for _, i := range all {
		switch {
		case i.Status != invoice.Draft:
			used = append(used, i.Number)
		case !i.Hidden && i.ID != 0:
			drafts = append(drafts, i)
		}
	}
	slices.SortFunc(drafts, func(a, b *invoice.Invoice) int { return cmp.Compare(a.ID, b.ID) })
	if more != nil && more.ID == 0 {
		drafts = append(drafts, more)
	}
	now, numbers := o.Now(), map[int64]string{}
	for _, d := range drafts {
		n := invoice.NextNumber(c.Format(d.Kind), now, used)
		numbers[d.ID] = n
		used = append(used, n)
	}
	return numbers, nil
}

// Send issues a draft today with this number and sends it. If it returns an error, the
// invoice's status tells what happened: a draft was not issued, one that is still being
// sent needs a Check.
func (o *Office) Send(ctx context.Context, id int64, number string) (*invoice.Invoice, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	inv, err := o.Invoice(id)
	if err != nil {
		return nil, err
	}
	if inv.Status != invoice.Draft {
		return inv, store.ErrNotDraft
	}
	c, err := o.Company(inv.CompanyID)
	if err != nil {
		return inv, err
	}
	now := o.Now()
	today := now.Format(time.DateOnly)
	if err := errors.Join(c.Check(), inv.Check(today), inv.CheckAccount(c)); err != nil {
		return inv, err
	}
	if number == "" || len(number) > 256 {
		return inv, errors.New("podaj numer faktury")
	}
	all, err := o.Invoices(c.ID)
	if err != nil {
		return inv, err
	}
	if slices.ContainsFunc(all, func(i *invoice.Invoice) bool { return i.Number == number }) {
		return inv, fmt.Errorf("numer %s jest już zajęty", number)
	}
	if inv.ShowsRate() && (inv.Corrected == nil || inv.RateNBP == "") {
		day := today
		if inv.Corrected != nil {
			day = inv.Corrected.IssueDate
		}
		r, err := o.rate(ctx, inv.Currency, inv.RateDay(day))
		if err != nil {
			return inv, err
		}
		inv.RateNBP, inv.RateDate, inv.RateTable = r.Value, r.Date, r.Table
	}
	g, err := o.gateway(c)
	if err != nil {
		return inv, err
	}
	draft := *inv
	inv.Number, inv.Seq = number, invoice.ParseNumber(c.Format(inv.Kind), now, number)
	inv.IssueDate, inv.Seller = today, *c
	if inv.XML, err = inv.BuildXML(now); err != nil {
		return &draft, err
	}
	s, err := g.Open(ctx)
	o.note(c, err)
	if err != nil {
		return &draft, err
	}
	// From here on it may be in KSeF, so this is written down first.
	inv.Status, inv.Delivery = invoice.Sending, invoice.Delivery{Session: s.Reference}
	if err := o.Advance(inv, invoice.Draft); err != nil {
		return &draft, err
	}
	ref, err := g.Send(ctx, s, inv.XML)
	var refused *ksef.Error
	if errors.As(err, &refused) && refused.HTTP >= 400 && refused.HTTP < 500 && refused.HTTP != 408 {
		return inv, errors.Join(err, o.back(inv, refused.Text))
	}
	if err != nil {
		return inv, fmt.Errorf("nie wiadomo, czy faktura dotarła do KSeF: %w", err)
	}
	inv.Delivery.Reference = ref
	if err := o.Advance(inv, invoice.Sending); err != nil {
		return inv, err
	}
	g.Close(ctx, s.Reference) // it would close by itself later
	return inv, o.finish(ctx, g, inv)
}

// Check finds out what happened to an invoice that was being sent.
func (o *Office) Check(ctx context.Context, id int64) (*invoice.Invoice, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	inv, err := o.Invoice(id)
	if err != nil || inv.Status != invoice.Sending {
		return inv, err
	}
	c, err := o.Company(inv.CompanyID)
	if err != nil {
		return inv, err
	}
	g, err := o.gateway(c)
	if err != nil {
		return inv, err
	}
	if inv.Delivery.Reference == "" {
		// In a closed session nothing can arrive any more, so what isn't there never will be.
		var answered *ksef.Error
		if err := g.Close(ctx, inv.Delivery.Session); err != nil && (!errors.As(err, &answered) || answered.HTTP != 400) {
			return inv, err
		}
		ref, err := g.Find(ctx, inv.Delivery.Session, inv.XML)
		if err != nil {
			return inv, err
		}
		if ref == "" {
			return inv, o.back(inv, "faktura nie dotarła do KSeF, wyślij ją jeszcze raz")
		}
		inv.Delivery.Reference = ref
		if err := o.Advance(inv, invoice.Sending); err != nil {
			return inv, err
		}
	}
	return inv, o.finish(ctx, g, inv)
}

// back makes an invoice a draft again; its number is free.
func (o *Office) back(inv *invoice.Invoice, reason string) error {
	inv.Status, inv.Number, inv.Seq, inv.IssueDate = invoice.Draft, "", 0, ""
	inv.Seller, inv.XML, inv.Delivery = invoice.Company{}, nil, invoice.Delivery{Error: reason}
	return o.Advance(inv, invoice.Sending)
}

func (o *Office) finish(ctx context.Context, g gateway, inv *invoice.Invoice) error {
	r, err := g.Wait(ctx, inv.Delivery.Session, inv.Delivery.Reference)
	if err != nil {
		return err
	}
	if !r.Accepted {
		return errors.Join(fmt.Errorf("KSeF odrzucił fakturę: %s", r.Reason), o.back(inv, r.Reason))
	}
	inv.Status, inv.Delivery.KSeFNumber, inv.Delivery.AcceptedAt = invoice.Accepted, r.KSeFNumber, r.AcceptedAt
	if err := o.Advance(inv, invoice.Sending); err != nil {
		return err
	}
	if upo, err := g.UPO(ctx, inv.Delivery.Session, inv.Delivery.Reference); err == nil { // or later, by Receipt
		inv.UPO = upo
		return o.SaveUPO(inv.ID, upo)
	}
	return nil
}

// Receipt is the UPO of an accepted invoice.
func (o *Office) Receipt(ctx context.Context, inv *invoice.Invoice) ([]byte, error) {
	if len(inv.UPO) > 0 {
		return inv.UPO, nil
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	c, err := o.Company(inv.CompanyID)
	if err != nil {
		return nil, err
	}
	g, err := o.gateway(c)
	if err != nil {
		return nil, err
	}
	upo, err := g.UPO(ctx, inv.Delivery.Session, inv.Delivery.Reference)
	if err != nil {
		return nil, err
	}
	inv.UPO = upo
	return upo, o.SaveUPO(inv.ID, upo)
}

// Correct makes a draft of a correction, from the state after the last one. If there is an
// unfinished correction already, it returns that.
func (o *Office) Correct(inv *invoice.Invoice) (*invoice.Invoice, error) {
	root := inv.ID
	if inv.Corrected != nil {
		root = inv.Corrected.RootID
	}
	all, err := o.Invoices(inv.CompanyID)
	if err != nil {
		return nil, err
	}
	var last *invoice.Invoice
	for _, i := range all {
		if i.ID != root && (i.Corrected == nil || i.Corrected.RootID != root) {
			continue
		}
		if i.Status == invoice.Draft || i.Status == invoice.Sending {
			return i, nil
		}
		if i.Archive != nil && !i.Archive.Correctable {
			return nil, errors.New("tej faktury nie można skorygować tutaj, bo nie jest zwykłą fakturą VAT albo ma już korektę w inFakcie")
		}
		if last == nil || i.ID > last.ID {
			last = i
		}
	}
	if last == nil {
		return nil, errors.New("nie ma faktury do skorygowania")
	}
	k := last.Correct()
	return k, o.SaveDraft(k)
}

// Restore takes a thing back from the archive. Templates don't catch up on what they missed
// there: if this month's day has passed, the next draft is for next month.
func (o *Office) Restore(kind string, id int64) error {
	if err := o.Hide(kind, id, false); err != nil || kind != store.Templates && kind != store.Companies {
		return err
	}
	all, err := o.Templates(0)
	if err != nil {
		return err
	}
	for _, t := range all {
		if (kind == store.Templates && t.ID == id || kind == store.Companies && t.CompanyID == id) && t.Due(o.Now()) {
			t.LastRun = o.Now().Format("2006-01")
			if err := o.SaveTemplate(t); err != nil {
				return err
			}
		}
	}
	return nil
}

// RunTemplates makes the drafts that are due this month. It returns how many.
func (o *Office) RunTemplates() (int, error) {
	all, err := o.Templates(0)
	if err != nil {
		return 0, err
	}
	companies, err := o.Companies()
	if err != nil {
		return 0, err
	}
	resting := map[int64]bool{}
	for _, c := range companies {
		resting[c.ID] = c.Hidden
	}
	n, now := 0, o.Now()
	for _, t := range all {
		if t.Hidden || resting[t.CompanyID] || !t.Due(now) {
			continue
		}
		if err := o.SaveDraft(t.Make(now)); err != nil {
			return n, err
		}
		t.LastRun = now.Format("2006-01")
		if err := o.SaveTemplate(t); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}
