package ui

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"faktury/internal/invoice"
	"faktury/internal/store"
)

// moveButton archives a thing, or brings it back from the archive.
func (w *Window) moveButton(kind string, id int64, name string, hidden bool) *gtk.Button {
	if hidden {
		return w.restoreButton(kind, id, name)
	}
	return w.archiveButton(kind, id, name)
}

func (w *Window) invoices() gtk.Widgetter {
	all, err := w.Office.Invoices(w.company.ID)
	if w.fail("Nie udało się odczytać faktur", err) {
		return adw.NewBin()
	}
	if len(all) == 0 {
		return empty("x-office-document-symbolic", "Nie ma jeszcze faktur", "", button("Nowa faktura", func() { w.edit(w.blank(), nil) }, "pill", "suggested-action"))
	}
	archived := 0
	for _, inv := range all {
		if inv.Hidden {
			archived++
		}
	}
	planned, _ := w.Office.DraftNumbers(w.company.ID, nil) // the numbers drafts will get
	gross := make([]invoice.Amount, len(all))
	for i, inv := range all {
		gross[i] = inv.Totals().Gross
		if inv.Corrected != nil { // a correction shows the amount after it
			gross[i] = inv.After().Gross
		}
	}
	// drafts have no date: they are the newest
	newest := func(i int) string { return cmp.Or(all[i].IssueDate, "9999") }
	t := w.newTable(store.Invoices, len(all), []col{
		{title: "Numer", cell: func(i int) gtk.Widgetter {
			if n := planned[all[i].ID]; all[i].Status == invoice.Draft && n != "" {
				l := text(n, "main", "planned")
				l.SetTooltipText(title(all[i]) + ". Ten numer dostanie przy wysyłce, jeśli szkice pójdą od najstarszego.")
				return l
			}
			return text(title(all[i]), "main")
		}, order: func(a, b int) int {
			return cmp.Or(cmp.Compare(newest(a), newest(b)), cmp.Compare(all[a].ID, all[b].ID))
		}},
		{title: "Nabywca", expand: true, cell: func(i int) gtk.Widgetter {
			return two(cmp.Or(all[i].Buyer.Name, "bez nabywcy"), all[i].Buyer.TaxID)
		}, order: func(a, b int) int { return polish(all[a].Buyer.Name, all[b].Buyer.Name) }},
		{title: "Wystawiona", cell: func(i int) gtk.Widgetter { return text(day(all[i].IssueDate)) }, order: func(a, b int) int {
			return cmp.Compare(newest(a), newest(b))
		}},
		{title: "Brutto", cell: func(i int) gtk.Widgetter {
			inv := all[i]
			sum := number(gross[i].Polish()+" "+inv.Currency, "main")
			if inv.Corrected == nil {
				return sum
			}
			sum.SetTooltipText("Kwota po korekcie")
			box := gtk.NewBox(gtk.OrientationVertical, 2)
			box.SetVAlign(gtk.AlignCenter)
			box.Append(sum)
			box.Append(number("zmiana "+signed(inv.Totals().Gross)+" "+inv.Currency, "dim-label", "caption"))
			return box
		}, order: func(a, b int) int {
			return cmp.Or(cmp.Compare(all[a].Currency, all[b].Currency), cmp.Compare(gross[a], gross[b]))
		}},
		{title: "Stan", cell: func(i int) gtk.Widgetter { return statusLabel(all[i]) }, order: func(a, b int) int {
			sa, _ := statusText(all[a])
			sb, _ := statusText(all[b])
			return cmp.Compare(sa, sb)
		}},
		{cell: func(i int) gtk.Widgetter {
			return buttons(w.moveButton(store.Invoices, all[i].ID, title(all[i]), all[i].Hidden))
		}},
	}, func(i int) { w.open(all[i].ID) })
	t.hidden = func(i int) bool { return all[i].Hidden }
	t.match = func(i int, s string) bool {
		inv := all[i]
		return strings.Contains(strings.ToLower(title(inv)+" "+planned[inv.ID]+" "+inv.Buyer.Name+" "+inv.Buyer.TaxID+" "+inv.Delivery.KSeFNumber), s)
	}
	return t.page(top(invoiceSummary(all, w.Office.Now()), "Nowa faktura", w.createHere), "Numer, nabywca, NIP", archived, "Nic tu nie ma")
}

func (w *Window) clients() gtk.Widgetter {
	all, err := w.Office.Clients()
	if w.fail("Nie udało się odczytać klientów", err) {
		return adw.NewBin()
	}
	if len(all) == 0 {
		return empty("system-users-symbolic", "Nie ma jeszcze klientów", "Klientów widzą wszystkie Twoje firmy.", button("Nowy klient", w.createHere, "pill", "suggested-action"))
	}
	products, err := w.Office.Products()
	if w.fail("Nie udało się odczytać produktów", err) {
		return adw.NewBin()
	}
	shown, withOwn, archived := 0, 0, 0
	own := make([]int, len(all)) // products for a client, not for everybody
	for i, c := range all {
		for _, p := range products {
			if !p.Hidden && slices.Contains(p.Clients, c.ID) {
				own[i]++
			}
		}
		switch {
		case c.Hidden:
			archived++
		case own[i] > 0:
			withOwn++
			fallthrough
		default:
			shown++
		}
	}
	taxID := func(c *invoice.Client) string {
		if c.IDKind == invoice.IDEU && c.TaxID != "" {
			return c.EUPrefix() + c.TaxID
		}
		return c.TaxID
	}
	t := w.newTable(store.Clients, len(all), []col{
		{title: "Nazwa", expand: true, cell: func(i int) gtk.Widgetter { return text(all[i].Name, "main") }, order: func(a, b int) int { return polish(all[a].Name, all[b].Name) }},
		{title: "NIP", cell: func(i int) gtk.Widgetter { return text(taxID(all[i])) }, order: func(a, b int) int { return lastIfEmpty(taxID(all[a]), taxID(all[b])) }},
		{title: "Adres", expand: true, cell: func(i int) gtk.Widgetter {
			return text(strings.Trim(all[i].Address1+", "+all[i].Address2, ", "), "dim-label")
		}, order: func(a, b int) int { return polish(all[a].Address2, all[b].Address2) }},
		{title: "Własne produkty", cell: func(i int) gtk.Widgetter {
			if own[i] == 0 {
				return text("")
			}
			return number(strconv.Itoa(own[i]))
		}, order: func(a, b int) int { return cmp.Compare(own[a], own[b]) }},
		{cell: func(i int) gtk.Widgetter {
			c := all[i]
			return buttons(iconButton("user-trash-symbolic", "Usuń", func() {
				w.fail("Nie udało się usunąć klienta", w.do("Usunięto klienta "+c.Name, func() error { return w.Office.DeleteClient(c.ID) }))
				w.refresh()
			}), w.moveButton(store.Clients, c.ID, c.Name, c.Hidden))
		}},
	}, func(i int) { w.editClient(all[i], nil) })
	t.hidden = func(i int) bool { return all[i].Hidden }
	t.match = func(i int, s string) bool {
		c := all[i]
		return strings.Contains(strings.ToLower(c.Name+" "+c.TaxID+" "+c.Address1+" "+c.Address2), s)
	}
	head := plural(shown, "klient", "klienci", "klientów")
	if withOwn > 0 {
		head += fmt.Sprintf(", %d z własnymi produktami", withOwn)
	}
	head += ". Widzą ich wszystkie Twoje firmy."
	return t.page(top(head, "Nowy klient", w.createHere), "Nazwa, NIP, adres", archived, "Nic tu nie ma")
}

func (w *Window) products() gtk.Widgetter {
	all, err := w.Office.Products()
	if w.fail("Nie udało się odczytać produktów", err) {
		return adw.NewBin()
	}
	if len(all) == 0 {
		return empty("view-list-symbolic", "Nie ma jeszcze produktów", "Produkty i usługi z tej listy wstawisz do faktury jednym kliknięciem. Widzą je wszystkie Twoje firmy.",
			button("Nowy produkt", w.createHere, "pill", "suggested-action"))
	}
	clients, err := w.Office.Clients()
	if w.fail("Nie udało się odczytać klientów", err) {
		return adw.NewBin()
	}
	shown, forSome, archived := 0, 0, 0
	for _, p := range all {
		switch {
		case p.Hidden:
			archived++
		case len(p.Clients) > 0:
			forSome++
			fallthrough
		default:
			shown++
		}
	}
	price := func(p *invoice.Product) float64 {
		v, _ := strconv.ParseFloat(strings.ReplaceAll(p.Price, ",", "."), 64)
		return v
	}
	forWhom := func(p *invoice.Product) string {
		if len(p.Clients) == 0 {
			return ""
		}
		return clientNames(p, clients)
	}
	t := w.newTable(store.Products, len(all), []col{
		{title: "Nazwa", expand: true, cell: func(i int) gtk.Widgetter { return text(all[i].Name, "main") }, order: func(a, b int) int { return polish(all[a].Name, all[b].Name) }},
		{title: "Netto", cell: func(i int) gtk.Widgetter { return number(invoice.PolishNumber(all[i].Price), "main") }, order: func(a, b int) int {
			return cmp.Compare(price(all[a]), price(all[b]))
		}},
		{title: "Jednostka", cell: func(i int) gtk.Widgetter { return text(all[i].Unit) }, order: func(a, b int) int { return polish(all[a].Unit, all[b].Unit) }},
		{title: "VAT", cell: func(i int) gtk.Widgetter { return text(invoice.FindRate(all[i].Rate).Label) }, order: func(a, b int) int {
			return cmp.Compare(invoice.FindRate(all[a].Rate).Label, invoice.FindRate(all[b].Rate).Label)
		}},
		{title: "PKWiU", cell: func(i int) gtk.Widgetter { return text(all[i].PKWiU) }, order: func(a, b int) int { return lastIfEmpty(all[a].PKWiU, all[b].PKWiU) }},
		{title: "Dla klientów", expand: true, cell: func(i int) gtk.Widgetter {
			if len(all[i].Clients) == 0 {
				return text("wszystkich", "dim-label")
			}
			return text(forWhom(all[i]))
		}, order: func(a, b int) int { return lastIfEmpty(forWhom(all[a]), forWhom(all[b])) }},
		{cell: func(i int) gtk.Widgetter {
			p := all[i]
			return buttons(iconButton("user-trash-symbolic", "Usuń", func() {
				w.fail("Nie udało się usunąć produktu", w.do("Usunięto produkt "+p.Name, func() error { return w.Office.DeleteProduct(p.ID) }))
				w.refresh()
			}), w.moveButton(store.Products, p.ID, p.Name, p.Hidden))
		}},
	}, func(i int) { w.editProduct(all[i], nil) })
	t.hidden = func(i int) bool { return all[i].Hidden }
	t.match = func(i int, s string) bool {
		return strings.Contains(strings.ToLower(all[i].Name+" "+forWhom(all[i])), s)
	}
	head := plural(shown, "produkt", "produkty", "produktów")
	if forSome > 0 {
		head += fmt.Sprintf(", %d tylko dla wybranych klientów", forSome)
	}
	head += ". Cenę z produktu możesz zmienić na fakturze."
	return t.page(top(head, "Nowy produkt", w.createHere), "Nazwa, klient", archived, "Nic tu nie ma")
}

func (w *Window) templates() gtk.Widgetter {
	all, err := w.Office.Templates(w.company.ID)
	if w.fail("Nie udało się odczytać szablonów", err) {
		return adw.NewBin()
	}
	if len(all) == 0 {
		return empty("view-refresh-symbolic", "Nie ma jeszcze szablonów", "Szablon tworzy gotowy szkic faktury: na żądanie albo co miesiąc. Możesz go też zrobić z istniejącej faktury.",
			button("Nowy szablon", w.createHere, "pill", "suggested-action"))
	}
	monthly, onDemand, archived := 0, 0, 0
	for _, t := range all {
		switch {
		case t.Hidden:
			archived++
		case t.Day > 0:
			monthly++
		default:
			onDemand++
		}
	}
	when := func(i int) string {
		if all[i].Day > 0 {
			return fmt.Sprintf("co miesiąc, %d. dnia", all[i].Day)
		}
		return "na żądanie"
	}
	day := func(i int) int { return cmp.Or(all[i].Day, 99) } // on demand last
	t := w.newTable(store.Templates, len(all), []col{
		{title: "Nazwa", expand: true, cell: func(i int) gtk.Widgetter { return text(all[i].Name, "main") }, order: func(a, b int) int { return polish(all[a].Name, all[b].Name) }},
		{title: "Nabywca", expand: true, cell: func(i int) gtk.Widgetter { return text(all[i].Invoice.Buyer.Name) }, order: func(a, b int) int {
			return polish(all[a].Invoice.Buyer.Name, all[b].Invoice.Buyer.Name)
		}},
		{title: "Kiedy", cell: func(i int) gtk.Widgetter { return text(when(i)) }, order: func(a, b int) int { return cmp.Compare(day(a), day(b)) }},
		{cell: func(i int) gtk.Widgetter {
			t := all[i]
			var make gtk.Widgetter = gtk.NewBox(gtk.OrientationHorizontal, 0)
			if !t.Hidden {
				make = button("Utwórz fakturę", func() {
					inv := t.Make(w.Office.Now())
					if !w.fail("Nie udało się utworzyć szkicu", w.Office.Record("Utworzono szkic z szablonu "+t.Name, func() error { return w.Office.SaveDraft(inv) })) {
						w.open(inv.ID)
					}
				})
			}
			return buttons(make, w.moveButton(store.Templates, t.ID, t.Name, t.Hidden))
		}},
	}, func(i int) { w.edit(nil, all[i]) })
	t.hidden = func(i int) bool { return all[i].Hidden }
	var parts []string
	if monthly > 0 {
		parts = append(parts, fmt.Sprintf("%d co miesiąc", monthly))
	}
	if onDemand > 0 {
		parts = append(parts, fmt.Sprintf("%d na żądanie", onDemand))
	}
	head := "Szablony: " + strings.Join(parts, ", ") + ". Szablon tworzy szkic, nigdy nie wysyła faktury sam."
	if parts == nil {
		head = "Szablon tworzy szkic, nigdy nie wysyła faktury sam."
	}
	return t.page(top(head, "Nowy szablon", w.createHere), "", archived, "Nic tu nie ma")
}

// signed writes an amount with its sign: "+12,00", "−5,00", "0,00".
func signed(a invoice.Amount) string {
	switch {
	case a > 0:
		return "+" + a.Polish()
	case a < 0:
		return "−" + (-a).Polish()
	}
	return a.Polish()
}
