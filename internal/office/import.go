package office

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"faktury/internal/infakt"
	"faktury/internal/invoice"
)

// Imported says what an import did.
type Imported struct {
	Company                     *invoice.Company
	Skipped                     []string // bank accounts
	Clients, Products, Invoices int      // new ones
	Missing                     int      // invoices without one of their files
	Last                        string
	FileError                   error // the first one
}

// Import copies clients, products and invoices from inFakt to a company. It can be repeated:
// what is here already stays as it is, and missing files are added. With settings it also
// replaces the company's data, bank accounts and defaults. A company without an ID is new.
func (o *Office) Import(ctx context.Context, c *invoice.Company, a *infakt.API, settings, pdfs bool) (*Imported, error) {
	done := &Imported{Company: c}
	clients, err := a.Clients(ctx)
	if err != nil {
		return nil, err
	}
	products, err := a.Products(ctx)
	if err != nil {
		return nil, err
	}
	if settings {
		// Before the invoices, which take the longest, so that a missing permission shows soon.
		if done.Company, err = owner(ctx, c, a); err != nil {
			return nil, err
		}
		if done.Company.Accounts, done.Skipped, err = a.Accounts(ctx); err != nil {
			return nil, err
		}
		c = done.Company
	}
	invoices, err := a.Invoices(ctx)
	if err != nil {
		return nil, err
	}
	// KSeF numbers start with the seller's NIP, so they tell if the key is another company's.
	// A test company has an invented NIP and may take anyone's.
	for _, i := range invoices {
		if n := i.Delivery.KSeFNumber; c.Env != invoice.Test && n != "" && !strings.HasPrefix(n, c.NIP+"-") {
			return nil, fmt.Errorf("to konto inFakt należy do innej firmy: faktura %s ma numer KSeF %s, a %s ma NIP %s", i.Number, n, c.Name, c.NIP)
		}
	}

	if settings {
		habits(c, invoices)
		if err := c.Check(); err != nil {
			return nil, fmt.Errorf("dane firmy w inFakcie są niepełne: %w", err)
		}
		if err := o.SaveCompany(c); err != nil {
			return nil, err
		}
	}

	known, err := o.Clients()
	if err != nil {
		return nil, err
	}
	refs := map[string]int64{}
	for _, k := range known {
		refs[k.Ref], refs[string(k.IDKind)+k.TaxID], refs["name "+k.Name] = k.ID, k.ID, k.ID
	}
	for _, k := range clients {
		if refs[k.Ref] != 0 || k.TaxID != "" && refs[string(k.IDKind)+k.TaxID] != 0 {
			continue
		}
		if err := o.SaveClient(k); err != nil {
			return done, err
		}
		refs[k.Ref], refs["name "+k.Name] = k.ID, k.ID
		if k.TaxID != "" {
			refs[string(k.IDKind)+k.TaxID] = k.ID
		}
		done.Clients++
	}
	have, err := o.Products()
	if err != nil {
		return done, err
	}
	old := map[string]bool{}
	for _, p := range have {
		old[p.Ref] = true
	}
	for _, p := range products {
		if old[p.Ref] {
			continue
		}
		if err := o.SaveProduct(p); err != nil {
			return done, err
		}
		done.Products++
	}

	here, err := o.Invoices(c.ID)
	if err != nil {
		return done, err
	}
	byRef := map[string]*invoice.Invoice{}
	for _, i := range here {
		if i.Archive != nil {
			byRef[i.Archive.Ref] = i
		}
	}
	latest := ""
	for _, i := range invoices {
		if i.Archive.Correctable && i.IssueDate >= latest {
			latest, done.Last = i.IssueDate, i.Number
		}
		i.CompanyID = c.ID
		if i.Buyer.TaxID != "" {
			i.Buyer.ID = refs[string(i.Buyer.IDKind)+i.Buyer.TaxID]
		} else {
			i.Buyer.ID = refs["name "+i.Buyer.Name]
		}
		if k := byRef[i.Archive.Ref]; k != nil {
			i.ID, i.Hidden = k.ID, k.Hidden // it may have been corrected or sent to KSeF in inFakt since
		} else {
			done.Invoices++
		}
		if err := o.SaveImported(i); err != nil {
			return done, err
		}
	}

	for n, i := range invoices {
		hasPDF, hasXML, err := o.Files(i.ID)
		if err != nil {
			return done, err
		}
		var pdf, xml []byte
		if pdfs && !hasPDF || i.Delivery.KSeFNumber != "" && !hasXML {
			a.Progress(fmt.Sprintf("Pobieram pliki: %d z %d", n+1, len(invoices)))
		}
		var errs []error
		if pdfs && !hasPDF {
			b, err := a.PDF(ctx, i)
			if errors.Is(err, infakt.ErrNoPrints) {
				pdfs = false
			}
			if err == nil {
				pdf = b
			}
			errs = append(errs, err)
		}
		if i.Delivery.KSeFNumber != "" && !hasXML {
			b, err := a.XML(ctx, i)
			if err == nil {
				xml = b
			}
			errs = append(errs, err)
		}
		if ctx.Err() != nil {
			return done, ctx.Err()
		}
		if err := errors.Join(errs...); err != nil {
			done.Missing++
			if done.FileError == nil {
				done.FileError = fmt.Errorf("%s: %w", i.Number, err)
			}
		}
		if pdf != nil || xml != nil {
			if err := o.SaveFiles(i.ID, pdf, xml); err != nil {
				return done, err
			}
		}
	}
	return done, nil
}

// owner is the company with the data it has in inFakt. A test company keeps its invented
// NIP, because its access to KSeF is for that one.
func owner(ctx context.Context, c *invoice.Company, a *infakt.API) (*invoice.Company, error) {
	from, err := a.Company(ctx)
	if err != nil {
		return nil, err
	}
	out := *c
	if c.ID == 0 {
		out.NIP = from.NIP
	} else if c.Env != invoice.Test && c.NIP != from.NIP {
		return nil, fmt.Errorf("to konto inFakt należy do innej firmy: %s ma NIP %s, a %s ma NIP %s", from.Name, from.NIP, c.Name, c.NIP)
	}
	out.Name, out.Address1, out.Address2 = from.Name, from.Address1, from.Address2
	if from.Phone != "" {
		out.Phone = from.Phone
	}
	return &out, nil
}

// habits sets the company's defaults to what its latest invoices have.
func habits(c *invoice.Company, all []*invoice.Invoice) {
	all = slices.Clone(all)
	slices.SortStableFunc(all, func(a, b *invoice.Invoice) int { return strings.Compare(b.IssueDate, a.IssueDate) })
	var latest []*invoice.Invoice
	format := func(correction bool) string {
		var numbers []string
		var days []time.Time
		for _, i := range all {
			day, err := time.Parse(time.DateOnly, i.IssueDate)
			if err != nil || i.Number == "" || strings.HasPrefix(i.Archive.Kind, "Faktura korygująca") != correction || len(numbers) == 12 {
				continue
			}
			numbers, days = append(numbers, i.Number), append(days, day)
			if !correction {
				latest = append(latest, i)
			}
		}
		return invoice.GuessFormat(numbers, days)
	}
	plain, correction := format(false), format(true)
	if plain != "" {
		c.NumberFormat = plain
	}
	if correction != "" && correction != c.NumberFormat {
		c.CorrectionFormat = correction
	}
	if len(latest) == 0 {
		return
	}
	var days []int
	var rates []string
	for _, i := range latest {
		days = append(days, i.PaymentDays)
		for _, l := range i.Lines {
			if slices.ContainsFunc(invoice.Rates, func(r invoice.Rate) bool { return r.Code == l.Rate }) {
				rates = append(rates, l.Rate)
			}
		}
	}
	c.PaymentDays = common(days)
	if len(rates) > 0 {
		c.DefaultRate = common(rates)
	}
	c.CashMethod = latest[0].Seller.CashMethod
	if i := slices.IndexFunc(latest, func(i *invoice.Invoice) bool { return i.ExemptionBasis != "" }); i >= 0 {
		c.ExemptionBasis = latest[i].ExemptionBasis
	}
}

// common is the most frequent one, or the first of them.
func common[T comparable](all []T) T {
	count := map[T]int{}
	for _, x := range all {
		count[x]++
	}
	best := all[0]
	for _, x := range all {
		if count[x] > count[best] {
			best = x
		}
	}
	return best
}
