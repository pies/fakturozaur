package ui

import (
	"context"
	"errors"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"faktury/internal/invoice"
	"faktury/internal/ksef"
	"faktury/internal/pdf"
)

// show is the page of an invoice that was sent.
func (w *Window) show(inv *invoice.Invoice) {
	head := adw.NewHeaderBar()
	old := inv.Archive
	ok := inv.Status == invoice.Accepted || old != nil
	var groups []gtk.Widgetter
	if ok {
		head.PackEnd(button("Otwórz PDF", func() { w.openPDF(inv) }, "suggested-action"))
		if old == nil || old.Correctable {
			head.PackEnd(button("Koryguj", func() {
				var k *invoice.Invoice
				err := w.Office.Record("Utworzono szkic korekty do "+inv.Number, func() (err error) {
					k, err = w.Office.Correct(inv)
					return err
				})
				if !w.fail("Nie można skorygować", err) {
					w.open(k.ID)
				}
			}))
		}
		head.PackEnd(button("Wystaw podobną", func() {
			c := inv.Copy()
			if !w.fail("Nie udało się skopiować", w.Office.Record("Utworzono szkic na podstawie "+inv.Number, func() error { return w.Office.SaveDraft(c) })) {
				w.open(c.ID)
			}
		}))
		if inv.Corrected == nil {
			head.PackEnd(iconButton("view-refresh-symbolic", "Zapisz jako szablon", func() { w.makeTemplate(inv) }))
		}
	} else {
		g := group("")
		g.SetDescription("Połączenie zostało przerwane i nie wiadomo, czy KSeF przyjął fakturę. Sprawdź to, zanim wystawisz ją ponownie.")
		g.Add(button("Sprawdź w KSeF", func() { w.check(inv) }, "suggested-action", "pill"))
		groups = append(groups, g)
	}

	t := inv.Totals()
	g := group("")
	if old != nil {
		g.SetTitle(html.EscapeString(old.Kind))
		g.SetDescription("Wystawiona w inFakcie")
	}
	info := func(name, value string) {
		if value != "" {
			g.Add(property(name, value))
		}
	}
	info("Nabywca", inv.Buyer.Name+"\n"+clientInfo(&inv.Buyer))
	info("Data wystawienia", day(inv.IssueDate))
	if k := inv.Corrected; k != nil {
		info("Koryguje", k.Number+" z "+day(k.IssueDate))
		info("Przyczyna korekty", k.Reason)
		info("Kwota po korekcie", inv.After().Gross.Polish()+" "+inv.Currency+" (przed korektą "+inv.Before().Gross.Polish()+")")
		info("Zmiana kwoty", signed(t.Gross)+" "+inv.Currency)
	} else {
		info("Kwota", t.Gross.Polish()+" "+inv.Currency+" (netto "+t.Net.Polish()+", VAT "+t.VAT.Polish()+")")
	}
	info("Termin płatności", day(inv.DueDate()))
	info("Numer KSeF", inv.Delivery.KSeFNumber)
	if !inv.Delivery.AcceptedAt.IsZero() {
		info("Przyjęta przez KSeF", inv.Delivery.AcceptedAt.Local().Format("2.01.2006 15:04"))
	}
	groups = append(groups, g)

	if len(inv.Lines) > 0 {
		l := group("Pozycje")
		for _, x := range inv.Lines {
			r := row(x.Name, invoice.PolishNumber(x.Quantity)+" "+x.Unit+" × "+invoice.PolishNumber(x.Price)+", VAT "+invoice.FindRate(x.Rate).Label)
			r.AddSuffix(gtk.NewLabel(x.Net().Polish()))
			l.Add(r)
		}
		groups = append(groups, l)
	}
	if ok {
		f := group("Pliki")
		f.Add(link("Zapisz PDF", "Dla nabywcy, z kodem QR", func() {
			b, err := w.render(inv)
			if !w.fail("Nie udało się zrobić PDF-a", err) {
				w.saveFile(inv.Number+".pdf", b)
			}
		}))
		if len(inv.XML) > 0 {
			f.Add(link("Zapisz XML", "Faktura w postaci, w jakiej przyjął ją KSeF", func() { w.saveFile(inv.Number+".xml", inv.XML) }))
		}
		if old == nil {
			f.Add(link("Zapisz UPO", "Urzędowe poświadczenie odbioru", func() {
				var upo []byte
				w.busy("Pobieram UPO…", func() (err error) {
					ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
					defer cancel()
					upo, err = w.Office.Receipt(ctx, inv)
					return err
				}, func(err error) {
					if !w.fail("Nie udało się pobrać UPO", err) {
						w.saveFile("UPO "+inv.Number+".xml", upo)
					}
				})
			}))
			f.Add(link("Sprawdź na stronie KSeF", "", func() {
				w.launch(ksef.Link(w.companyOf(inv).Env, inv.Seller.NIP, inv.IssueDate, inv.XML))
			}))
		}
		groups = append(groups, f)
	}
	view := adw.NewToolbarView()
	view.AddTopBar(head)
	view.SetContent(column(wide, groups...))
	w.nav.Push(adw.NewNavigationPage(view, title(inv)))
}

func (w *Window) companyOf(inv *invoice.Invoice) *invoice.Company {
	for _, c := range w.companies {
		if c.ID == inv.CompanyID {
			return c
		}
	}
	return &inv.Seller
}

func (w *Window) check(inv *invoice.Invoice) {
	var got *invoice.Invoice
	w.busy("Pytam KSeF…", func() (err error) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		got, err = w.Office.Check(ctx, inv.ID)
		return err
	}, func(err error) {
		if got != nil && got.Status != invoice.Sending {
			w.nav.Pop()
			w.open(got.ID)
		}
		w.fail("Wynik sprawdzenia", err)
	})
}

func (w *Window) launch(uri string) {
	if runtime.GOOS == "darwin" { // GTK there doesn't know the default apps
		w.fail("Nie udało się otworzyć", exec.Command("/usr/bin/open", uri).Run())
		return
	}
	w.fail("Nie udało się otworzyć", gio.AppInfoLaunchDefaultForURI(uri, nil))
}

// render is the PDF: the original one of an imported invoice, or one drawn here.
func (w *Window) render(inv *invoice.Invoice) ([]byte, error) {
	if inv.Archive == nil {
		return pdf.Render(inv, w.companyOf(inv))
	}
	if len(inv.PDF) == 0 {
		return nil, errors.New("Ta faktura nie ma PDF-a z inFaktu. Powtórz import z pobieraniem PDF-ów.")
	}
	return inv.PDF, nil
}

// openPDF shows the PDF in the system's viewer.
func (w *Window) openPDF(inv *invoice.Invoice) {
	name := "Podgląd"
	if inv.Status == invoice.Draft && inv.Number == "" { // with the number it will get
		if all, err := w.Office.DraftNumbers(inv.CompanyID, inv); err == nil && all[inv.ID] != "" {
			planned := *inv
			planned.Number = all[inv.ID]
			inv = &planned
		}
	} else if inv.Number != "" {
		name = strings.ReplaceAll(inv.Number, "/", "-")
	}
	b, err := w.render(inv)
	if w.fail("Nie udało się zrobić PDF-a", err) {
		return
	}
	dir, err := os.MkdirTemp("", "faktury-")
	if w.fail("Nie udało się zrobić PDF-a", err) {
		return
	}
	file := filepath.Join(dir, name+".pdf")
	if !w.fail("Nie udało się zrobić PDF-a", os.WriteFile(file, b, 0o600)) {
		w.launch(gio.NewFileForPath(file).URI())
	}
}
