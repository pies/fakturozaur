package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"faktury/internal/infakt"
	"faktury/internal/invoice"
	"faktury/internal/ksef"
	"faktury/internal/office"
)

var idKinds = []struct {
	kind  invoice.IDKind
	label string
}{
	{invoice.IDNIP, "NIP"},
	{invoice.IDEU, "VAT UE"},
	{invoice.IDOther, "Inny numer (spoza Unii)"},
	{invoice.IDNone, "Bez numeru (osoba prywatna)"},
}

// clientFields are the rows of a client's data.
func clientFields(c *invoice.Client, fixedID bool) *adw.PreferencesGroup {
	g := group("")
	g.Add(entry("Nazwa albo imię i nazwisko", c.Name, func(s string) { c.Name = s }))
	var labels []string
	at := 0
	for i, k := range idKinds {
		labels = append(labels, k.label)
		if k.kind == c.IDKind {
			at = i
		}
	}
	number := entry("Numer podatkowy", c.TaxID, func(s string) { c.TaxID = s })
	number.SetVisible(c.IDKind != invoice.IDNone)
	kind := choice("Rodzaj numeru podatkowego", labels, at, func(i int) {
		c.IDKind = idKinds[i].kind
		number.SetVisible(c.IDKind != invoice.IDNone)
	})
	kind.SetSensitive(!fixedID)
	number.SetSensitive(!fixedID)
	g.Add(kind)
	g.Add(number)
	g.Add(entry("Adres (ulica i numer)", c.Address1, func(s string) { c.Address1 = s }))
	g.Add(entry("Kod i miejscowość", c.Address2, func(s string) { c.Address2 = s }))
	g.Add(entry("Kraj (dwuliterowy kod, np. PL, DE)", c.Country, func(s string) { c.Country = strings.ToUpper(s) }))
	g.Add(entry("E-mail (nieobowiązkowy)", c.Email, func(s string) { c.Email = s }))
	if !fixedID {
		g.Add(languageRow(c.Language, func(s string) { c.Language = s }))
	}
	return g
}

func languageRow(code string, f func(string)) *adw.ComboRow {
	var labels []string
	at := 0
	for i, l := range invoice.Languages {
		labels = append(labels, l.Label)
		if l.Code == code {
			at = i
		}
	}
	return choice("Język faktury (PDF)", labels, at, func(i int) { f(invoice.Languages[i].Code) })
}

func tidy(c *invoice.Client) {
	switch c.IDKind {
	case invoice.IDNone:
		c.TaxID = ""
	case invoice.IDNIP:
		c.TaxID = strings.TrimPrefix(invoice.CleanID(c.TaxID), "PL")
	case invoice.IDEU:
		c.TaxID = strings.TrimPrefix(invoice.CleanID(c.TaxID), c.EUPrefix())
	}
}

// editClient changes a client, or adds one with the id 0.
func (w *Window) editClient(old *invoice.Client, saved func(*invoice.Client)) {
	c := *old
	b := w.keep(key("client", c.ID), func() any { return &c }, func(j []byte) error {
		var n invoice.Client
		err := json.Unmarshal(j, &n)
		if err == nil {
			n.ID, c = old.ID, n
		}
		return err
	})
	name := "Klient"
	if c.ID == 0 {
		name = "Nowy klient"
	}
	groups := []gtk.Widgetter{clientFields(&c, false)}
	if c.ID != 0 {
		groups = append(groups, w.clientProducts(&c))
	}
	w.kept(name, "Zapisz", b, func() error {
		tidy(&c)
		label := "Zmieniono klienta " + c.Name
		if c.ID == 0 {
			label = "Dodano klienta " + c.Name
		}
		if err := w.do(label, func() error { return w.Office.UpdateClient(&c) }); err != nil {
			return err
		}
		if saved != nil {
			saved(&c)
		}
		w.refresh()
		return nil
	}, groups...)
}

// clientProducts lists the products that are for this client and not for everybody.
func (w *Window) clientProducts(c *invoice.Client) gtk.Widgetter {
	g := group("Produkty tego klienta")
	g.SetDescription("Produkty bez przypisania są dla wszystkich klientów. Przypisanie zmienisz w każdym produkcie.")
	list := boxed()
	var fill func()
	fill = func() {
		all, err := w.Office.Products()
		if w.fail("Nie udało się odczytać produktów", err) {
			return
		}
		list.RemoveAll()
		list.SetVisible(false)
		for _, p := range all {
			if !p.Hidden && len(p.Clients) > 0 && p.For(c.ID) {
				list.Append(link(p.Name, productInfo(p), func() { w.editProduct(p, func(*invoice.Product) { fill() }) }))
				list.SetVisible(true)
			}
		}
	}
	fill()
	g.SetHeaderSuffix(iconButton("list-add-symbolic", "Nowy produkt dla tego klienta", func() {
		w.editProduct(w.blankProduct(c), func(*invoice.Product) { fill() })
	}))
	g.Add(list)
	return g
}

// blankProduct is a new product for a client, or for everybody.
func (w *Window) blankProduct(c *invoice.Client) *invoice.Product {
	p := &invoice.Product{Unit: "szt.", Rate: w.company.DefaultRate}
	if c != nil {
		p.Clients = []int64{c.ID}
	}
	return p
}

// pickClient chooses the buyer of an invoice.
func (w *Window) pickClient(picked func(*invoice.Client)) {
	all, err := w.Office.Clients()
	if w.fail("Nie udało się odczytać klientów", err) {
		return
	}
	add := func() { w.editClient(&invoice.Client{IDKind: invoice.IDNIP, Country: "PL", Language: "pl"}, picked) }
	if len(all) == 0 {
		add()
		return
	}
	all = slices.DeleteFunc(all, func(c *invoice.Client) bool { return c.Hidden })
	var d *adw.Dialog
	list := boxed()
	fill := func(search string) {
		list.RemoveAll()
		for _, c := range all {
			if matches(c.Name+" "+c.TaxID, search) {
				list.Append(link(c.Name, clientInfo(c), func() { d.Close(); picked(c) }))
			}
		}
	}
	fill("")
	g := group("")
	g.Add(entry("Szukaj", "", fill))
	d = w.form("Wybierz nabywcę", "Nowy klient", func() error { add(); return nil }, g, list)
}

// editProduct changes a product, or adds one with the id 0.
func (w *Window) editProduct(old *invoice.Product, saved func(*invoice.Product)) {
	p := *old
	p.Clients = slices.Clone(old.Clients)
	clients, err := w.Office.Clients()
	if w.fail("Nie udało się odczytać klientów", err) {
		return
	}
	price := ""
	if p.Price != "" {
		price = invoice.PolishNumber(p.Price)
	}
	type typed struct { // the price as it is written
		Product invoice.Product
		Price   string
	}
	b := w.keep(key("product", p.ID), func() any { return typed{p, price} }, func(j []byte) error {
		var n typed
		err := json.Unmarshal(j, &n)
		if err == nil {
			p, price = n.Product, n.Price
			p.ID = old.ID
		}
		return err
	})
	g := group("")
	g.Add(entry("Nazwa", p.Name, func(s string) { p.Name = s }))
	g.Add(entry("Jednostka", p.Unit, func(s string) { p.Unit = s }))
	g.Add(entry("Cena netto", price, func(s string) { price = s }))
	g.Add(rateRow("Stawka VAT", p.Rate, func(s string) { p.Rate = s }))
	g.Add(entry("PKWiU (nieobowiązkowe)", p.PKWiU, func(s string) { p.PKWiU = strings.TrimSpace(s) }))
	whom := group("Dla kogo")
	whom.SetDescription("Bez zaznaczenia produkt jest dla wszystkich klientów.")
	whom.SetVisible(len(clients) > 0)
	for _, c := range clients {
		if c.Hidden && !slices.Contains(p.Clients, c.ID) {
			continue
		}
		whom.Add(toggle(c.Name, clientInfo(c), slices.Contains(p.Clients, c.ID), func(on bool) {
			p.Clients = slices.DeleteFunc(p.Clients, func(id int64) bool { return id == c.ID })
			if on {
				p.Clients = append(p.Clients, c.ID)
			}
		}))
	}
	name := "Produkt"
	if p.ID == 0 {
		name = "Nowy produkt"
	}
	w.kept(name, "Zapisz", b, func() (err error) {
		if p.Price, err = invoice.ParseDecimal(price, 8); err != nil {
			return errors.New("cena netto: wpisz liczbę, np. 120,50")
		}
		if err := p.Check(); err != nil {
			return err
		}
		label := "Zmieniono produkt " + p.Name
		if p.ID == 0 {
			label = "Dodano produkt " + p.Name
		}
		if err := w.do(label, func() error { return w.Office.SaveProduct(&p) }); err != nil {
			return err
		}
		if saved != nil {
			saved(&p)
		}
		w.refresh()
		return nil
	}, g, whom)
}

// clientNames says whom a product is for.
func clientNames(p *invoice.Product, clients []*invoice.Client) string {
	var names []string
	for _, c := range clients {
		if slices.Contains(p.Clients, c.ID) {
			names = append(names, c.Name)
		}
	}
	if names == nil {
		return "wszyscy klienci"
	}
	return strings.Join(names, ", ")
}

func rateRow(title, code string, f func(string)) *adw.ComboRow {
	var labels []string
	at := 0
	for i, r := range invoice.Rates {
		labels = append(labels, r.Label)
		if r.Code == code {
			at = i
		}
	}
	return choice(title, labels, at, func(i int) { f(invoice.Rates[i].Code) })
}

// productPicker is the name of a line on an invoice. A click on it opens a search in the products.
type productPicker struct {
	*gtk.MenuButton
	search *gtk.SearchEntry
	shown  []string // the names in the list, with "—" for the line
	enter  func()   // what Enter in the search does: takes the first product, or adds a new one
}

// pickProduct makes the button for a line. Products for this buyer only come first, and those
// for others only are left out. What isn't there yet can be added as a new product.
func (w *Window) pickProduct(name string, buyer *invoice.Client, picked func(*invoice.Product)) *productPicker {
	const hint = "Wybierz produkt"
	label := gtk.NewLabel(name)
	label.SetWrap(true)
	label.SetWrapMode(pango.WrapWordChar)
	label.SetXAlign(0)
	label.SetHExpand(true)
	if name == "" {
		label.SetText(hint)
		label.AddCSSClass("dim-label")
	}
	b := &productPicker{MenuButton: gtk.NewMenuButton(), search: gtk.NewSearchEntry()}
	b.SetChild(label)
	b.SetAlwaysShowArrow(true)
	b.SetTooltipText(hint)
	b.SetHExpand(true)
	b.SetVAlign(gtk.AlignStart)
	b.AddCSSClass("product")

	pop := gtk.NewPopover()
	pop.AddCSSClass("products")
	b.search.SetPlaceholderText("Szukaj produktu")
	// The buyer's own products, a line, and those for everybody.
	own, common, line := boxed(), boxed(), gtk.NewSeparator(gtk.OrientationHorizontal)
	lists := gtk.NewBox(gtk.OrientationVertical, 8)
	lists.Append(own)
	lists.Append(line)
	lists.Append(common)
	scroll := gtk.NewScrolledWindow()
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetPropagateNaturalHeight(true)
	scroll.SetMaxContentHeight(360)
	scroll.SetChild(lists)
	none := gtk.NewLabel("Nie ma takiego produktu")
	none.AddCSSClass("dim-label")
	none.SetMarginTop(6)
	none.SetMarginBottom(6)
	newLabel := gtk.NewLabel("")
	newLabel.SetWrap(true)
	newLabel.SetWrapMode(pango.WrapWordChar)
	newLabel.SetMaxWidthChars(40)

	var all []*invoice.Product
	var clients []*invoice.Client
	var client *invoice.Client // invoices imported without a tax number may know only the name
	choose := func(p *invoice.Product) { pop.Popdown(); picked(p) }
	add := func() {
		p := w.blankProduct(client)
		p.Name = strings.TrimSpace(b.search.Text())
		pop.Popdown()
		w.editProduct(p, picked)
	}
	var found []*invoice.Product
	fill := func() {
		search := strings.TrimSpace(b.search.Text())
		own.RemoveAll()
		common.RemoveAll()
		found = nil
		mine := 0
		for _, p := range all {
			if !matches(p.Name, search) {
				continue
			}
			found = append(found, p)
			info, to := productInfo(p), common
			if len(p.Clients) > 0 {
				if client != nil {
					to = own
					mine++
				} else {
					info += " · " + clientNames(p, clients)
				}
			}
			r := row(p.Name, info)
			r.SetActivatable(true)
			r.ConnectActivated(func() { choose(p) })
			to.Append(r)
		}
		b.shown = nil
		for _, p := range found {
			if len(b.shown) == mine && mine > 0 && len(found) > mine {
				b.shown = append(b.shown, "—")
			}
			b.shown = append(b.shown, p.Name)
		}
		own.SetVisible(mine > 0)
		common.SetVisible(len(found) > mine)
		line.SetVisible(mine > 0 && len(found) > mine)
		scroll.SetVisible(len(found) > 0)
		none.SetVisible(len(found) == 0)
		if newLabel.SetText("Dodaj nowy produkt"); search != "" {
			newLabel.SetText("Dodaj nowy produkt „" + search + "”")
		}
	}
	b.search.ConnectChanged(fill)
	b.search.ConnectStopSearch(pop.Popdown)
	b.enter = func() {
		if len(found) > 0 {
			choose(found[0])
		} else {
			add()
		}
	}
	b.search.ConnectActivate(b.enter)
	newButton := button("", add, "flat")
	newButton.SetChild(newLabel)
	box := gtk.NewBox(gtk.OrientationVertical, 8)
	box.SetSizeRequest(400, -1)
	box.Append(b.search)
	box.Append(scroll)
	box.Append(none)
	box.Append(newButton)
	pop.SetChild(box)
	pop.ConnectShow(func() {
		var err error
		if all, err = w.Office.Products(); err == nil {
			clients, err = w.Office.Clients()
		}
		if err != nil {
			pop.Popdown()
			w.fail("Nie udało się odczytać produktów", err)
			return
		}
		all = slices.DeleteFunc(all, func(p *invoice.Product) bool { return p.Hidden })
		client = nil
		for _, c := range clients {
			if c.ID == buyer.ID || buyer.ID == 0 && c.Name == buyer.Name {
				client = c
				break
			}
		}
		if client != nil {
			all = slices.DeleteFunc(all, func(p *invoice.Product) bool { return !p.For(client.ID) })
		}
		// The buyer's own ones first, each part in the order of the alphabet.
		slices.SortStableFunc(all, func(a, b *invoice.Product) int {
			if client != nil {
				if n := min(len(b.Clients), 1) - min(len(a.Clients), 1); n != 0 {
					return n
				}
			}
			return alphabetically(a.Name, b.Name)
		})
		b.search.SetText("")
		fill()
		b.search.GrabFocus()
	})
	b.SetPopover(pop)
	return b
}

var plain = strings.NewReplacer("ą", "a", "ć", "c", "ę", "e", "ł", "l", "ń", "n", "ó", "o", "ś", "s", "ź", "z", "ż", "z")

// alphabetically compares names as in a Polish dictionary, near enough: ą right after a.
func alphabetically(a, b string) int {
	key := func(s string) string {
		var out strings.Builder
		for _, r := range strings.ToLower(s) {
			if p := plain.Replace(string(r)); p != string(r) {
				out.WriteString(p + "\uffff") // after the plain letter, before the next one
			} else {
				out.WriteRune(r)
			}
		}
		return out.String()
	}
	if n := strings.Compare(key(a), key(b)); n != 0 {
		return n
	}
	return strings.Compare(a, b)
}

// matches says if a text has all the words of a search, also typed without Polish letters.
func matches(text, search string) bool {
	text = plain.Replace(strings.ToLower(text))
	for _, word := range strings.Fields(plain.Replace(strings.ToLower(search))) {
		if !strings.Contains(text, word) {
			return false
		}
	}
	return true
}

// importInfakt copies an inFakt account to a company, or makes a new company of it.
func (w *Window) importInfakt(c *invoice.Company) {
	name, about := "Nowa firma", "Firma powstanie z danych w inFakcie. Skopiują się też klienci, produkty, faktury i korekty."
	if c == nil {
		c = newCompany()
	} else {
		name, about = c.Name, "Skopiują się klienci, produkty, faktury i korekty. Import można powtórzyć: dojdą tylko nowe rzeczy."
	}
	if c.Env == invoice.Test {
		about += " To firma testowa: nie wysyłaj z niej faktur z danymi prawdziwych klientów, bo środowisko testowe KSeF nie chroni danych."
	}
	key := ""
	settings := len(c.Accounts) == 0 // later they are kept here
	pdfs := c.Env != invoice.Test    // a trial shouldn't change anything in inFakt by default
	g := group("")
	g.SetDescription("W inFakcie otwórz Ustawienia → Inne opcje → API i wygeneruj klucz z uprawnieniami do odczytu: faktur (api:invoices:read), danych konta (api:account:read) i rachunków bankowych (api:sensitive:bank_accounts:read). Po imporcie możesz go usunąć. Aplikacja go nie zapisuje.")
	secret := adw.NewPasswordEntryRow()
	secret.SetTitle("Klucz API inFakt")
	secret.ConnectChanged(func() { key = strings.TrimSpace(secret.Text()) })
	g.Add(secret)
	if c.ID != 0 {
		g.Add(toggle("Dane firmy, rachunki i ustawienia faktur", "Zastąpią te, które są tutaj. Bez nich wystarczy odczyt faktur.", settings, func(b bool) { settings = b }))
	}
	g.Add(toggle("Pobierz też PDF-y faktur", "inFakt oznaczy faktury jako wydrukowane", pdfs, func(b bool) { pdfs = b }))
	what := group("")
	what.Add(row("Do firmy", name))
	what.SetDescription(about)
	var d *adw.Dialog
	d = w.form("Import z inFaktu", "Importuj", func() error {
		if key == "" {
			return errors.New("wklej klucz API z inFaktu")
		}
		ctx, cancel := context.WithCancel(context.Background())
		var got *office.Imported
		w.progress("Łączę z inFaktem…", cancel, func(say func(string)) (err error) {
			return w.Office.Record("Import z inFaktu", func() error {
				got, err = w.Office.Import(ctx, c, infakt.New(key, say), settings, pdfs)
				return err
			})
		}, func(err error) {
			cancel()
			w.showUndo()
			if got != nil && got.Company.ID != 0 {
				c = got.Company // another try goes on with it
				w.remember(c)
			}
			if errors.Is(err, context.Canceled) {
				w.toast("Import przerwany. To, co już doszło, zostaje.")
				return
			}
			if w.fail("Import się nie udał", err) {
				return
			}
			d.ForceClose()
			text := fmt.Sprintf("Nowi klienci: %d\nNowe produkty: %d\nNowe faktury i korekty: %d", got.Clients, got.Products, got.Invoices)
			if settings {
				text += fmt.Sprintf("\nRachunki bankowe: %d\n\nFormat numeru faktury: %s\nFormat numeru korekty: %s\nDomyślna stawka VAT: %s\nTermin płatności w dniach: %d\n\nUstawienia faktur są odczytane z ostatnich faktur, sprawdź je w danych firmy.",
					len(c.Accounts), c.NumberFormat, c.CorrectionFormat, invoice.FindRate(c.DefaultRate).Label, c.PaymentDays)
			} else if got.Last != "" {
				text += "\n\nOstatni numer faktury w inFakcie to " + got.Last + ". Ustaw taki sam format w danych firmy, a numeracja pójdzie dalej."
			}
			if len(got.Skipped) > 0 {
				text += "\n\nPominięte rachunki (powtórzone albo z błędnym numerem): " + strings.Join(got.Skipped, ", ")
			}
			if got.Missing > 0 {
				text += fmt.Sprintf("\n\nFaktury bez części plików: %d. Powtórz import, żeby je uzupełnić.\n%s", got.Missing, got.FileError)
			}
			a := adw.NewAlertDialog("Import zakończony", text)
			a.AddResponse("ok", "OK")
			a.Present(w)
		})
		return errStay
	}, g, what)
}

func newCompany() *invoice.Company {
	return &invoice.Company{Env: invoice.Prod, DefaultRate: "23", PaymentDays: 14,
		NumberFormat: invoice.DefaultFormat, CorrectionFormat: invoice.DefaultCorrectionFormat}
}

var currencies = []string{"PLN", "EUR", "USD", "GBP", "CHF", "CZK", "DKK", "NOK", "SEK"}

// editCompany changes a company, or adds one.
func (w *Window) editCompany(old *invoice.Company) {
	c := *newCompany()
	name := "Nowa firma"
	if old != nil {
		c, name = *old, "Firma"
		c.Accounts = slices.Clone(old.Accounts)
	}
	edited := []*invoice.Account{}
	b := w.keep(key("company", c.ID), func() any {
		now := c
		now.Accounts = nil
		for _, a := range edited {
			if *a != (invoice.Account{Currency: a.Currency}) { // an empty one is not a change
				now.Accounts = append(now.Accounts, *a)
			}
		}
		if edited == nil { // not shown yet
			now.Accounts = c.Accounts
		}
		return now
	}, func(j []byte) error {
		var n invoice.Company
		err := json.Unmarshal(j, &n)
		if err == nil {
			n.ID, c = c.ID, n
		}
		return err
	})
	data := group("")
	data.Add(entry("Nazwa", c.Name, func(s string) { c.Name = s }))
	data.Add(entry("Krótka nazwa, w menu (nieobowiązkowa)", c.Short, func(s string) { c.Short = s }))
	nip := entry("NIP", c.NIP, func(s string) { c.NIP = invoice.Digits(s) })
	nip.SetSensitive(old == nil) // access to KSeF and the sent invoices belong to it
	data.Add(nip)
	data.Add(entry("Adres (ulica i numer)", c.Address1, func(s string) { c.Address1 = s }))
	data.Add(entry("Kod i miejscowość", c.Address2, func(s string) { c.Address2 = s }))
	data.Add(entry("E-mail (nieobowiązkowy)", c.Email, func(s string) { c.Email = s }))
	data.Add(entry("Telefon (nieobowiązkowy)", c.Phone, func(s string) { c.Phone = s }))

	accounts := group("Rachunki bankowe")
	accounts.SetDescription("Faktura dostaje pierwszy rachunek w swojej walucie. Inny można wybrać na fakturze.")
	var addAccount func(a invoice.Account)
	addAccount = func(a invoice.Account) {
		p := &a
		edited = append(edited, p)
		e := adw.NewExpanderRow()
		show := func() {
			e.SetTitle(p.Currency)
			e.SetSubtitle(p.Number)
		}
		e.SetUseMarkup(false)
		e.AddRow(choice("Waluta", currencies, slices.Index(currencies, p.Currency), func(i int) { p.Currency = currencies[i]; show() }))
		e.AddRow(entry("Numer rachunku", p.Number, func(s string) { p.Number = invoice.CleanID(s); show() }))
		e.AddRow(entry("SWIFT (dla przelewów z zagranicy)", p.SWIFT, func(s string) { p.SWIFT = invoice.CleanID(s) }))
		e.AddRow(entry("Nazwa banku (nieobowiązkowa)", p.Bank, func(s string) { p.Bank = s }))
		e.SetExpanded(p.Number == "")
		show()
		accounts.Add(e)
	}
	for _, a := range c.Accounts {
		addAccount(a)
	}
	accounts.SetHeaderSuffix(iconButton("list-add-symbolic", "Dodaj rachunek", func() {
		next := "PLN"
		for _, code := range currencies {
			if !slices.ContainsFunc(edited, func(a *invoice.Account) bool { return a.Currency == code }) {
				next = code
				break
			}
		}
		addAccount(invoice.Account{Currency: next})
	}))
	if len(c.Accounts) == 0 {
		addAccount(invoice.Account{Currency: "PLN"})
	}

	defaults := group("Faktury")
	defaults.Add(rateRow("Domyślna stawka VAT", c.DefaultRate, func(s string) { c.DefaultRate = s }))
	defaults.Add(entry("Podstawa zwolnienia, np. art. 113 ust. 1 ustawy o VAT", c.ExemptionBasis, func(s string) { c.ExemptionBasis = s }))
	defaults.Add(spin("Termin płatności w dniach", 0, 365, c.PaymentDays, func(n int) { c.PaymentDays = n }))
	defaults.Add(toggle("Metoda kasowa", "Tylko dla firm, które tak rozliczają VAT", c.CashMethod, func(b bool) { c.CashMethod = b }))
	defaults.Add(entry("Format numeru faktury", c.NumberFormat, func(s string) { c.NumberFormat = s }))
	defaults.Add(entry("Format numeru korekty", c.CorrectionFormat, func(s string) { c.CorrectionFormat = s }))

	save := func() error {
		c.Accounts = nil
		for _, a := range edited {
			if a.Number == "" {
				continue
			}
			if slices.ContainsFunc(c.Accounts, func(b invoice.Account) bool { return invoice.SameAccount(b.Number, a.Number) }) {
				return fmt.Errorf("rachunek %s jest dwa razy", a.Number)
			}
			c.Accounts = append(c.Accounts, *a)
		}
		if err := c.Check(); err != nil {
			return err
		}
		label, added := "Zmieniono dane firmy "+c.Name, c.ID == 0
		if added {
			label = "Dodano firmę " + c.Name
		}
		if err := w.do(label, func() error { return w.Office.SaveCompany(&c) }); err != nil {
			return err
		}
		switch {
		case added:
			w.remember(&c) // a new one issues the invoices
		case !c.Hidden && w.company != nil && w.company.ID == c.ID:
			w.setCompany(&c)
		default:
			w.reload()
		}
		return nil
	}
	if old == nil {
		var d *adw.Dialog
		from := group("")
		from.Add(link("Pobierz wszystko z inFaktu", "Dane firmy, rachunki, klienci, produkty i faktury", func() { d.Close(); w.importInfakt(nil) }))
		d = w.kept(name, "Zapisz", b, save, from, data, accounts, defaults)
		return
	}
	about := "Brak"
	if cr, err := w.Office.Credentials(old); err != nil {
		about = err.Error()
	} else if cr != nil {
		about = cr.Describe()
	}
	var d *adw.Dialog
	more := group("")
	access := link("Dostęp do KSeF", about, func() { d.Close(); w.access(old) })
	access.AddPrefix(w.ksefBadge(old))
	more.Add(access)
	more.Add(link("Importuj z inFaktu", "Dane firmy, rachunki, klienci, produkty i faktury", func() { d.Close(); w.importInfakt(old) }))
	more.Add(link("Usuń firmę", "Razem ze szkicami i szablonami", func() {
		w.ask("Usunąć firmę?", old.Name+" zniknie razem z fakturami, szkicami, szablonami i dostępem do KSeF. Możesz to cofnąć, dopóki nie zamkniesz aplikacji.", "Usuń firmę", nil, func() {
			if !w.fail("Nie udało się usunąć firmy", w.do("Usunięto firmę "+old.Name, func() error { return w.Office.RemoveCompany(old) })) {
				b.drop()
				d.Close()
				w.setCompany(nil)
			}
		})
	}))
	d = w.kept(name, "Zapisz", b, save, more, data, accounts, defaults)
}

// access sets how a company logs in to KSeF.
func (w *Window) access(c *invoice.Company) {
	if c == nil {
		return
	}
	var crt, key []byte
	var password, token string
	cert := group("Certyfikat KSeF (zalecany)")
	cert.SetDescription("Pobierz certyfikat do uwierzytelniania z Aplikacji Podatnika KSeF. Dostaniesz dwa pliki, .crt i .key, a hasło do klucza ustawisz tam samodzielnie.")
	crtRow, keyRow := row("Plik certyfikatu", "Nie wybrano"), row("Plik klucza", "Nie wybrano")
	crtRow.AddSuffix(button("Wybierz", func() {
		w.readFile("Plik certyfikatu (.crt)", func(name string, b []byte) { crt = b; crtRow.SetSubtitle(filepath.Base(name)) })
	}))
	keyRow.AddSuffix(button("Wybierz", func() {
		w.readFile("Plik klucza (.key)", func(name string, b []byte) { key = b; keyRow.SetSubtitle(filepath.Base(name)) })
	}))
	cert.Add(crtRow)
	cert.Add(keyRow)
	pass := adw.NewPasswordEntryRow()
	pass.SetTitle("Hasło do klucza")
	pass.ConnectChanged(func() { password = pass.Text() })
	cert.Add(pass)

	old := group("Albo token KSeF")
	old.SetDescription("Przy generowaniu tokenu w Aplikacji Podatnika zaznacz „wystawianie faktur” (wysyłka, jej stan i UPO) oraz „przeglądanie faktur” (faktury przychodzące). Innych uprawnień aplikacja nie używa, a token z mniejszymi jest bezpieczniejszy. Przepisy ograniczają ważność tokenów, więc certyfikat wystarczy na dłużej.")
	secret := adw.NewPasswordEntryRow()
	secret.SetTitle("Token")
	secret.ConnectChanged(func() { token = strings.TrimSpace(secret.Text()) })
	old.Add(secret)

	var d *adw.Dialog
	d = w.form("Dostęp do KSeF", "Sprawdź i zapisz", func() error {
		cr := &ksef.Credentials{Token: token}
		if token == "" {
			if crt == nil || key == nil {
				return errors.New("wybierz pliki certyfikatu i klucza albo wpisz token")
			}
			var err error
			if cr, err = ksef.ReadCertificate(crt, key, password); err != nil {
				return err
			}
		}
		w.busy("Loguję do KSeF…", func() error {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			return w.Office.Record("Zmieniono dostęp do KSeF firmy "+c.Name, func() error { return w.Office.SetCredentials(ctx, c, cr) })
		}, func(err error) {
			if !w.fail("Nie udało się zalogować do KSeF", err) {
				d.ForceClose()
				w.toastUndo("Dostęp do KSeF działa", w.undo)
				w.showUndo()
				w.refresh()
			}
		})
		return errStay
	}, cert, old, ksefHelp(w, c.Env))
}

// ksefHelp links to where a certificate or a token comes from.
func ksefHelp(w *Window, env invoice.Env) gtk.Widgetter {
	g := group("Skąd je wziąć")
	web := func(title, about, uri string) {
		r := row(title, about)
		r.SetActivatable(true)
		r.SetTooltipText(uri)
		r.ConnectActivated(func() { w.launch(uri) })
		r.AddSuffix(gtk.NewImageFromIconName("adw-external-link-symbolic"))
		g.Add(r)
	}
	if env == invoice.Test {
		web("Aplikacja Podatnika KSeF, wersja testowa", "Certyfikaty i tokeny do testów, tylko z wymyślonymi danymi", "https://ap-test.ksef.mf.gov.pl/")
	} else {
		web("Aplikacja Podatnika KSeF", "Zaloguj się Profilem Zaufanym albo podpisem. Certyfikat: Certyfikat › Wnioskuj o certyfikat. Tam też wygenerujesz token.", "https://ap.ksef.mf.gov.pl/web/")
	}
	web("Krok po kroku: jak uzyskać dostęp do KSeF", "Poradnik Ministerstwa Finansów dla JDG i małych firm", "https://ksef.podatki.gov.pl/krok-po-kroku-jdg-i-msp")
	web("Certyfikaty KSeF", "Czym są, na ile wystarczają i ile można ich mieć", "https://ksef.podatki.gov.pl/informacje-ogolne-ksef-20/certyfikaty-ksef/")
	return g
}

// errStay keeps a form open without a message.
var errStay = errors.New("")
