package ui

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"faktury/internal/invoice"
	"faktury/internal/office"
)

// received lists the invoices the company got, from KSeF. They are asked for once a run, when
// the page shows, and again with the button.
func (w *Window) received() gtk.Widgetter {
	c := w.company
	all, err := w.Office.Received(c.ID)
	if w.fail("Nie udało się odczytać faktur przychodzących", err) {
		return gtk.NewBox(gtk.OrientationVertical, 0)
	}
	if w.fetched == nil {
		w.fetched = map[int64]string{}
	}
	note, asked := w.fetched[c.ID]
	if !asked {
		w.fetched[c.ID] = "Pobieram nowe faktury z KSeF…"
		w.fetchReceived(c, false)
		note = w.fetched[c.ID]
	}
	fetch := button("Pobierz z KSeF", func() { w.fetchReceived(c, true) }, "suggested-action")
	if len(all) == 0 {
		text := "Faktury, na których Twoja firma jest nabywcą. Aplikacja pobiera je z KSeF; token potrzebuje do tego uprawnienia „przeglądanie faktur”."
		if note != "" {
			text += "\n\n" + note
		}
		return empty("mail-inbox-symbolic", "Nie ma jeszcze faktur przychodzących", text,
			button("Pobierz z KSeF", func() { w.fetchReceived(c, true) }, "pill", "suggested-action"))
	}
	list := boxed()
	shown := map[string]func(){} // show a change of payment in a row
	fill := func() {
		list.RemoveAll()
		shown = map[string]func(){}
		for _, r := range all {
			text := strings.ToLower(r.Number + " " + r.Seller.Name + " " + r.Seller.NIP + " " + r.KSeFNumber)
			if !strings.Contains(text, strings.ToLower(w.search)) {
				continue
			}
			name := r.Seller.Name
			if name == "" {
				name = "NIP " + r.Seller.NIP
			}
			info := r.Number + " · " + day(r.IssueDate)
			if r.Type == "Kor" {
				info = "Korekta " + info
			}
			if r.Due != "" {
				info += " · termin " + day(r.Due)
			}
			item := row(name, info)
			item.SetActivatable(true)
			item.ConnectActivated(func() { w.showReceived(c, r) })
			badge := gtk.NewLabel("")
			badge.SetVAlign(gtk.AlignCenter)
			item.AddSuffix(badge)
			sum := gtk.NewLabel(money(r.Gross) + " " + r.Currency)
			sum.AddCSSClass("numeric")
			item.AddSuffix(sum)
			var paid *gtk.Button
			if r.Paid != "invoice" { // one that says it is paid stays so
				paid = iconButton("", "", func() { w.markPaid(c, r, r.Paid == "") })
				paid.SetVAlign(gtk.AlignCenter)
				paid.AddCSSClass("flat")
				item.AddSuffix(paid)
			}
			item.AddSuffix(gtk.NewImageFromIconName("go-next-symbolic"))
			show := func() {
				text, color := dueBadge(r, w.Office.Now())
				badge.SetText(text)
				badge.SetVisible(text != "")
				badge.SetCSSClasses(append([]string{"badge"}, strings.Fields(color)...))
				if paid != nil {
					paid.SetIconName("object-select-symbolic")
					paid.SetTooltipText("Oznacz jako zapłaconą")
					if r.Paid != "" {
						paid.SetIconName("edit-undo-symbolic")
						paid.SetTooltipText("Oznacz jako niezapłaconą")
					}
				}
				if r.Paid != "" {
					item.AddCSSClass("paid")
				} else {
					item.RemoveCSSClass("paid")
				}
			}
			show()
			shown[r.KSeFNumber] = show
			list.Append(item)
		}
		if list.FirstChild() == nil {
			list.Append(row("Nic nie pasuje do wyszukiwania", ""))
		}
	}
	s := gtk.NewSearchEntry()
	s.SetPlaceholderText("Sprzedawca, numer, NIP")
	s.SetText(w.search)
	s.ConnectSearchChanged(func() { w.search = strings.TrimSpace(s.Text()); fill() })
	fill()
	summary := func() string {
		text := receivedSummary(all, w.Office.Now())
		if due := toPay(all, w.Office.Now()); due != "" {
			text += " · " + due
		}
		if note != "" {
			text += "\n" + note
		}
		return text
	}
	line := topLabel(summary())
	w.paidShown = func(r *office.Got) { // in place, so that the page stays where it is
		if show := shown[r.KSeFNumber]; show != nil {
			show()
		}
		line.SetText(summary())
	}
	return column(wide, topWith(line, "", nil, fetch), s, list)
}

// receivedSummary tells about this month's received invoices.
func receivedSummary(all []*office.Got, now time.Time) string {
	month, n := now.Format("2006-01"), 0
	for _, r := range all {
		if strings.HasPrefix(r.IssueDate, month) {
			n++
		}
	}
	if n == 0 {
		return "W " + monthsIn[now.Month()-1] + " nie ma jeszcze faktur przychodzących"
	}
	return "W " + monthsIn[now.Month()-1] + " " + plural(n, "faktura przychodząca", "faktury przychodzące", "faktur przychodzących")
}

// toPay tells how many received invoices wait to be paid, and how many of them are late.
func toPay(all []*office.Got, now time.Time) string {
	open, late := 0, 0
	for _, r := range all {
		if r.Paid == "" && r.Due != "" {
			open++
			if daysTo(r.Due, now) < 0 {
				late++
			}
		}
	}
	switch {
	case open == 0:
		return ""
	case late == 0:
		return fmt.Sprintf("do zapłaty: %d", open)
	}
	return fmt.Sprintf("do zapłaty: %d, po terminie: %d", open, late)
}

// daysTo is how many days are left until a day: 0 today, -1 yesterday.
func daysTo(iso string, now time.Time) int {
	d, err := time.ParseInLocation(time.DateOnly, iso, time.Local)
	if err != nil {
		return 1 << 30
	}
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	return int(math.Round(d.Sub(today).Hours() / 24))
}

// dueBadge says how an invoice stands, and in what color: paid, late (red), due within two
// days (orange) or a week (yellow). Later ones need nothing.
func dueBadge(r *office.Got, now time.Time) (text, color string) {
	switch n := daysTo(r.Due, now); {
	case r.Paid != "":
		return "Zapłacona", ""
	case r.Due == "" || n > 7:
		return "", ""
	case n < -1:
		return fmt.Sprintf("Po terminie %d dni", -n), "red"
	case n == -1:
		return "Po terminie 1 dzień", "red"
	case n == 0:
		return "Termin dziś", "orange"
	case n == 1:
		return "Termin jutro", "orange"
	case n == 2:
		return "Termin za 2 dni", "orange"
	default:
		return fmt.Sprintf("Termin za %d dni", n), "yellow"
	}
}

func (w *Window) markPaid(c *invoice.Company, r *office.Got, paid bool) {
	if w.fail("Nie udało się zapisać", w.Office.MarkPaid(c.ID, r.KSeFNumber, paid)) {
		return
	}
	r.Paid = ""
	if paid {
		r.Paid = w.Office.Now().Format(time.DateOnly)
	}
	if w.paidShown != nil && w.stack.VisibleChildName() == "received" {
		w.paidShown(r)
		return
	}
	w.refresh()
}

// fetchReceived asks KSeF for new invoices. Loud shows a dialog while it waits, and the errors;
// otherwise they go to the line above the list.
func (w *Window) fetchReceived(c *invoice.Company, loud bool) {
	var n int
	work := func() (err error) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if n, err = w.Office.FetchReceived(ctx, c); err != nil {
			return err
		}
		_, err = w.Office.FetchReceivedXML(ctx, c) // for the payment days
		return err
	}
	done := func(err error) {
		switch {
		case err != nil && loud:
			w.fetched[c.ID] = ""
			w.fail("Nie udało się pobrać faktur z KSeF", err)
		case err != nil:
			w.fetched[c.ID] = "Nie udało się pobrać nowych faktur: " + textOf(err)
		case n == 0:
			w.fetched[c.ID] = "Nie ma nowych faktur w KSeF."
		default:
			w.fetched[c.ID] = ""
			w.toast(plural(n, "nowa faktura przychodząca", "nowe faktury przychodzące", "nowych faktur przychodzących"))
		}
		if w.stack.VisibleChildName() == "received" && w.company == c {
			w.refresh()
		}
	}
	if loud {
		w.busy("Pobieram faktury z KSeF…", work, done)
		return
	}
	go func() {
		err := work()
		glib.IdleAdd(func() { done(err) })
	}()
}

// money is an amount from KSeF: "1 234,50".
func money(v float64) string {
	return invoice.Amount(math.Round(v * 100)).Polish()
}

// showReceived shows a received invoice, read from its XML.
func (w *Window) showReceived(c *invoice.Company, r *office.Got) {
	var x []byte
	w.busy("Pobieram fakturę z KSeF…", func() (err error) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		x, err = w.Office.ReceivedXML(ctx, c, r.KSeFNumber)
		return err
	}, func(err error) {
		if w.fail("Nie udało się pobrać faktury", err) {
			return
		}
		inv, err := invoice.ReadReceived(x)
		if w.fail("Nie udało się odczytać faktury", err) {
			return
		}
		currency := r.Currency
		who := group("Sprzedawca")
		who.Add(row(firstOf(inv.Seller.Name, r.Seller.Name), strings.Join(nonEmpty("NIP "+r.Seller.NIP, inv.Seller.Address1, inv.Seller.Address2), ", ")))

		what := group("Faktura")
		what.Add(row("Numer", r.Number))
		what.Add(row("Numer KSeF", r.KSeFNumber))
		dates := "wystawiona " + day(r.IssueDate)
		if inv.Fa.Sold != "" && inv.Fa.Sold != r.IssueDate {
			dates += ", sprzedaż " + day(inv.Fa.Sold)
		}
		what.Add(row("Daty", dates))
		what.Add(row("Kwoty", fmt.Sprintf("netto %s, VAT %s PLN, brutto %s %s", money(r.Net), money(r.VAT), money(r.Gross), currency)))

		lines := group("Pozycje")
		for _, l := range inv.Fa.Lines {
			about := strings.TrimSpace(invoice.PolishNumber(l.Quantity) + " " + l.Unit)
			if l.Price != "" {
				about += " × " + invoice.PolishNumber(l.Price)
			}
			if l.Rate != "" {
				about += ", VAT " + l.Rate
				if !strings.ContainsAny(l.Rate, "zwnpo") {
					about += "%"
				}
			}
			lr := row(l.Name, about)
			if l.Net != "" {
				net := gtk.NewLabel(invoice.PolishNumber(l.Net))
				net.AddCSSClass("numeric")
				lr.AddSuffix(net)
			}
			lines.Add(lr)
		}
		lines.SetVisible(len(inv.Fa.Lines) > 0)

		pay := group("Płatność")
		if r.Paid != "invoice" {
			pay.Add(toggle("Zapłacona", "Oznaczona w Fakturozaurze", r.Paid != "", func(on bool) { w.markPaid(c, r, on) }))
		}
		if len(inv.Fa.Payment.Due) > 0 {
			pay.Add(row("Termin", day(inv.Fa.Payment.Due[0])))
		}
		if inv.Fa.Payment.Paid == "1" {
			pay.Add(row("Zapłacono", ""))
		}
		for _, a := range inv.Fa.Payment.Accounts {
			ar := row("Rachunek", spaced(a.Number)+strings.TrimSuffix(" · "+a.Bank, " · "))
			number := a.Number
			copyButton := iconButton("edit-copy-symbolic", "Kopiuj numer rachunku", func() {
				w.Clipboard().SetText(number)
				w.toast("Skopiowano numer rachunku")
			})
			copyButton.SetVAlign(gtk.AlignCenter)
			copyButton.AddCSSClass("flat")
			ar.AddSuffix(copyButton)
			pay.Add(ar)
		}

		files := group("")
		files.Add(link("Zapisz XML", "Faktura w postaci, w jakiej jest w KSeF", func() { w.saveFile(r.Number+".xml", x) }))
		if r.HasAttachment {
			files.SetDescription("Faktura ma załącznik; jest w pliku XML.")
		}
		w.form(r.Number, "", nil, who, what, lines, pay, files)
	})
}

func firstOf(s ...string) string {
	for _, x := range s {
		if x != "" {
			return x
		}
	}
	return ""
}

func nonEmpty(s ...string) []string {
	var out []string
	for _, x := range s {
		if x != "" && x != "NIP " {
			out = append(out, x)
		}
	}
	return out
}
