package ui

import (
	"encoding/json"
	"fmt"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/zalando/go-keyring"

	"faktury/internal/invoice"
	"faktury/internal/ksef"
	"faktury/internal/office"
	"faktury/internal/stats"
	"faktury/internal/store"
)

// TestScreens goes through the app with an invented company, sends an invoice to KSeF's
// test environment and takes pictures. UI_SHOTS is the folder for them, UI_SHOT a program
// that does "screenshot file.png", such as gnome-extensions/test-shell, on whose display it runs.
func TestScreens(t *testing.T) {
	dir := os.Getenv("UI_SHOTS")
	if dir == "" {
		t.Skip("UI_SHOTS is not set")
	}
	keyring.MockInit()
	s, err := store.Open(filepath.Join(t.TempDir(), "f.db"))
	if err != nil {
		t.Fatal(err)
	}
	app := adw.NewApplication("local.pies.FakturyTest", gio.ApplicationNonUnique)
	var w *Window
	shot := func(name string) {
		if out, err := exec.Command(os.Getenv("UI_SHOT"), "screenshot", filepath.Join(dir, name+".png")).CombinedOutput(); err != nil {
			t.Errorf("%s: %v %s", name, err, out)
		}
	}
	var draft *invoice.Invoice
	steps := []func(){
		func() { shot("01-welcome"); w.addTest() },
		func() {
			if w.company == nil {
				t.Error("no test company")
				app.Quit()
				return
			}
			w.company.Accounts = []invoice.Account{{Currency: "PLN", Number: "61109010140000071219812874"}, {Currency: "PLN", Number: "PL27114020040000300201355387", Bank: "Drugi bank"}}
			w.Office.SaveCompany(w.company)
			w.Office.SaveClient(&invoice.Client{Name: "Nabywca Testowy sp. z o.o.", IDKind: invoice.IDNIP, TaxID: invoice.RandomNIP(), Country: "PL", Address1: "ul. Próbna 2", Address2: "00-002 Warszawa", Language: "pl+en"})
			w.Office.SaveProduct(&invoice.Product{Name: "Usługa programistyczna", Unit: "godz.", Price: "150", Rate: "23"})
			w.reload()
			shot("02-empty")
			var show func(x gtk.Widgetter)
			show = func(x gtk.Widgetter) { // as if the pointer was on the heart
				if p, ok := x.(*gtk.Popover); ok && p.HasCSSClass("says") {
					p.Popup()
				}
				for c := gtk.BaseWidget(x).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
					show(c)
				}
			}
			show(w.toasts)
			w.pickClient(func(*invoice.Client) {})
		},
		func() { shot("03-pick"); w.dialogs[0].ForceClose() },
		func() {
			clients, _ := w.Office.Clients()
			draft = w.blank()
			draft.Buyer, draft.Language = *clients[0], "pl+en"
			draft.Lines = []invoice.Line{{Name: "Usługa programistyczna i utrzymanie systemu / Software development and system maintenance", Quantity: "12.5", Unit: "godz.", Price: "150", Rate: "23"}, w.blankLine()}
			draft.Lines[1].Name, draft.Lines[1].Price = "Konsultacje", "99.99"
			w.Office.SaveDraft(draft)
			w.open(draft.ID)
		},
		func() {
			shot("04-editor")
			w.SetDefaultSize(620, 800)
		},
		func() { shot("04-editor-narrow"); w.SetDefaultSize(960, 800) },
		func() { shot("04-editor-middle"); w.SetDefaultSize(1800, 900) },
		func() {
			shot("04-editor-wide")
			w.SetDefaultSize(1200, 800)
			w.editor.removeLine(0)
		},
		func() {
			shot("04-line-removed")
			if saved, _ := w.Office.Invoice(draft.ID); len(saved.Lines) != 2 {
				t.Error("saved without asking")
			}
			if !w.editor.unsaved() {
				t.Error("the change is not seen")
			}
			w.editor.leave(func() { t.Error("left without asking") })
		},
		func() {
			shot("04-leave")
			if all, _ := w.Office.Unsaved(); !strings.Contains(all[key("draft", draft.ID)], "Konsultacje") {
				t.Errorf("no copy of the draft: %v", all)
			}
			if saved, _ := w.Office.Invoice(draft.ID); len(saved.Lines) != 2 {
				t.Error("the draft changed before saving")
			}
			w.VisibleDialog().ForceClose()
			w.editor.undo()
			if l := w.editor.inv.Lines; len(l) != 2 || l[0].Price != "150" {
				t.Errorf("the line is not back: %+v", l)
			}
			if w.editor.unsaved() {
				t.Error("unsaved after undo")
			}
		},
		func() {
			shot("04-line-back")
			w.editor.sale.Activate()
		},
		func() {
			shot("04-sale-date")
			w.editor.sale.Activate()
			w.editor.addLine()
		},
		func() {
			shot("04-product-search")
			e := w.editor
			if len(e.names) != 3 {
				t.Errorf("%d lines", len(e.names))
			}
			e.names[2].search.SetText("USLUGA prog")
		},
		func() {
			shot("04-product-found")
			w.editor.names[2].enter()
		},
		func() {
			shot("04-product-picked")
			if l := w.editor.inv.Lines[2]; l.Name != "Usługa programistyczna" || l.Price != "150" || l.Quantity != "1" {
				t.Errorf("not picked: %+v", l)
			}
			w.editor.names[2].Popup()
			w.editor.names[2].search.SetText("Szkolenie")
		},
		func() {
			shot("04-product-unknown")
			w.editor.names[2].enter()
		},
		func() {
			shot("04-product-new")
			w.dialogs[0].ForceClose()
			w.editor.account.SetSelected(1)
			if w.editor.inv.Account != "PL27114020040000300201355387" {
				t.Errorf("account %q", w.editor.inv.Account)
			}
			w.editor.save()
			w.editor.undo()
			if w.editor.inv.Account != "" {
				t.Errorf("account after undo %q", w.editor.inv.Account)
			}
			w.editor.account.SetSelected(1)
			w.editor.save()
			w.editor.account.Activate()
		},
		func() {
			shot("04-account")
			w.editor.undo() // the account
			w.editor.undo() // the product
			w.editor.undo() // the line
			if n := len(w.editor.inv.Lines); n != 2 {
				t.Errorf("%d lines after undo", n)
			}
			w.editor.send()
		},
		func() {
			shot("04-send")
			w.editor.deliver("FV/1/12/2026")
		},
		func() {
			shot("05-sent")
			got, _ := w.Office.Invoice(draft.ID)
			if got.Status != invoice.Accepted {
				t.Errorf("not accepted: %+v", got.Delivery)
				app.Quit()
				return
			}
			k, err := w.Office.Correct(got)
			if err != nil {
				t.Error(err)
			}
			w.open(k.ID)
		},
		func() { shot("06-correction"); w.makeTemplate(draft) },
		func() { shot("07-template"); w.nav.PopToTag("home"); w.refresh() },
		func() { shot("08-list"); w.SetDefaultSize(700, 800) },
		func() { shot("08-list-narrow"); w.SetDefaultSize(1200, 800); w.stack.SetVisibleChildName("products") },
		func() { shot("09-products"); w.stack.SetVisibleChildName("companies") },
		func() { shot("10-companies"); w.editCompany(w.company) },
		func() {
			shot("11-company")
			w.dialogs[0].ForceClose()
			c := *w.company // as if the app crashed while it was typed
			c.Short = "Testowa"
			j, _ := json.Marshal(c)
			w.Office.KeepUnsaved(key("company", c.ID), string(j))
			w.editCompany(w.company)
		},
		func() {
			shot("11-company-restored")
			if w.company.Short != "" {
				t.Error("the company changed before saving")
			}
			w.dialogs[0].Close()
		},
		func() {
			shot("11-company-ask")
			for d := w.VisibleDialog(); d != nil; d = w.VisibleDialog() {
				d.ForceClose()
			}
			if all, _ := w.Office.Unsaved(); !strings.Contains(all[key("company", w.company.ID)], "Testowa") {
				t.Errorf("the copy is gone: %v", all)
			}
			w.Office.KeepUnsaved(key("company", w.company.ID), "")
			w.access(w.company)
		},
		func() { shot("12-access"); w.dialogs[0].ForceClose(); w.importInfakt(w.company) },
		func() {
			shot("13-import")
			w.dialogs[0].ForceClose()
			w.editClient(&invoice.Client{Country: "PL"}, nil)
		},
		func() { shot("14-client"); w.dialogs[0].ForceClose(); w.editCompany(nil) },
		func() { shot("15-new-company"); w.dialogs[0].ForceClose(); w.importInfakt(nil) },
		func() {
			shot("16-new-import")
			w.dialogs[0].ForceClose()
			c, _ := w.Office.Clients()
			w.Office.SaveProduct(&invoice.Product{Name: "Tylko dla Nabywcy", Unit: "godz.", Price: "99", Rate: "23", Clients: []int64{c[0].ID}})
			w.Office.SaveClient(&invoice.Client{Name: "Inny klient", IDKind: invoice.IDNone, Country: "PL"})
			w.Office.SaveProduct(&invoice.Product{Name: "Tylko dla innego", Unit: "godz.", Price: "1", Rate: "23", Clients: []int64{c[0].ID + 1}})
			w.Office.SaveProduct(&invoice.Product{Name: "Analiza", Unit: "szt.", Price: "500", Rate: "23", Clients: []int64{c[0].ID}})
			w.Office.SaveProduct(&invoice.Product{Name: "Audyt", Unit: "szt.", Price: "800", Rate: "23"})
			w.stack.SetVisibleChildName("products")
			w.refresh()
		},
		func() { shot("17-products"); c, _ := w.Office.Clients(); w.editClient(c[len(c)-1], nil) },
		func() {
			shot("18-client-products")
			p, _ := w.Office.Products()
			w.editProduct(p[0], nil) // over the client
		},
		func() {
			shot("19-product-clients")
			w.dialogs[1].ForceClose()
			w.dialogs[0].ForceClose()
			w.stack.SetVisibleChildName("clients")
			w.refresh()
		},
		func() { // a form that was only opened closes without asking
			c, _ := w.Office.Clients()
			p, _ := w.Office.Products()
			for i, open := range []func(){
				func() { w.editClient(c[0], nil) },
				func() { w.editClient(&invoice.Client{IDKind: invoice.IDNIP, Country: "PL", Language: "pl"}, nil) },
				func() { w.editProduct(p[0], nil) },
				func() { w.editProduct(w.blankProduct(nil), nil) },
				func() { w.editCompany(w.company) },
				func() { w.editCompany(nil) },
			} {
				open()
				for glib.MainContextDefault().Iteration(false) {
				}
				if sheet := sheetOf(w.dialogs[len(w.dialogs)-1]); sheet == nil {
					t.Errorf("form %d has no sheet", i)
				} else if b, ok := gtk.BaseWidget(sheet).ComputeBounds(w); !ok || int(b.Width()) >= w.Width() {
					t.Errorf("form %d: a click beside it would not be seen (%v)", i, ok) // its bounds are the sheet, not the window
				}
				w.dialogs[len(w.dialogs)-1].Close()
				for glib.MainContextDefault().Iteration(false) {
				}
				if len(w.dialogs) > 0 || w.VisibleDialog() != nil {
					t.Errorf("form %d asks without changes", i)
					for d := w.VisibleDialog(); d != nil; d = w.VisibleDialog() {
						d.ForceClose()
					}
				}
			}
		},
		func() {
			shot("20-clients")
			c, _ := w.Office.Clients()
			d := w.blank()
			for _, x := range c {
				if x.Name == "Nabywca Testowy sp. z o.o." {
					d.Buyer = *x
				}
			}
			w.Office.SaveDraft(d)
			w.open(d.ID)
		},
		func() { w.editor.names[0].Popup() },
		func() {
			shot("20-pick-product")
			got := w.editor.names[0].shown
			if want := "Analiza|Tylko dla Nabywcy|—|Audyt|Usługa programistyczna"; strings.Join(got, "|") != want {
				t.Errorf("order %q", strings.Join(got, "|"))
			}
			w.editor.names[0].Popdown()
			w.nav.PopToTag("home")
			w.stack.SetVisibleChildName("invoices")
			w.unfolded["invoices"] = true
			w.do("Zarchiwizowano: FV/1/12/2026", func() error { return w.Office.Hide("invoices", draft.ID, true) })
			w.reload()
		},
		func() {
			shot("21-archive")
			w.undo()
			if i, _ := w.Office.Invoice(draft.ID); i.Hidden || i.Status != invoice.Accepted {
				t.Errorf("%+v", i)
			}
			w.editCompany(w.company)
			c := w.company
			w.ask("Usunąć firmę?", "tekst", "Usuń firmę", nil, func() {})
			w.do("Usunięto firmę", func() error { return w.Office.RemoveCompany(c) })
		},
		func() {
			shot("22-remove-company")
			w.dialogs[0].ForceClose()
			w.reload()
			if w.company != nil {
				t.Error("the company is still there")
			}
			w.undo()
			if w.company == nil {
				t.Error("the company is not back")
			} else if cr, err := w.Office.Credentials(w.company); cr == nil {
				t.Error("its credentials are not back:", err)
			}
		},
		func() {
			shot("23-company-back")
			for d := w.VisibleDialog(); d != nil; d = w.VisibleDialog() {
				d.ForceClose()
			}
			second := &invoice.Company{Env: invoice.Prod, Name: "Druga Firma sp. z o.o.", NIP: "1111111111", Address1: "ul. Inna 3", Address2: "00-003 Warszawa",
				NumberFormat: invoice.DefaultFormat, CorrectionFormat: invoice.DefaultCorrectionFormat, DefaultRate: "23"}
			if err := w.Office.SaveCompany(second); err != nil {
				t.Fatal(err)
			}
			first := w.company
			w.reload()
			w.reorder(second.ID, first.ID, false)
			if w.companies[0].ID != second.ID || w.company.ID != first.ID {
				t.Errorf("order %d %d, chosen %d", w.companies[0].ID, w.companies[1].ID, w.company.ID)
			}
			w.stack.SetVisibleChildName("companies")
			w.refresh()
		},
		func() {
			shot("23-companies")
			sent, _ := w.Office.Invoice(draft.ID) // as if another company had sent it to this one
			r := ksef.Received{KSeFNumber: "6841434639-20261205-ABCDEF-01", Number: sent.Number, IssueDate: sent.IssueDate,
				Stored: "2026-12-05T10:00:00+00:00", Net: 1974.99, VAT: 454.25, Gross: 2429.24, Currency: "PLN", Type: "Vat"}
			r.Seller.NIP, r.Seller.Name = "5265877635", "Dostawca sp. z o.o."
			j, _ := json.Marshal(r)
			w.Office.SaveReceived(w.company.ID, r.KSeFNumber, j)
			w.Office.SaveReceivedXML(w.company.ID, r.KSeFNumber, sent.XML)
			due := regexp.MustCompile(`<Termin>[^<]*</Termin>`)
			for i, days := range []int{-5, 1, 4, -20} { // late, soon, in a week, and one that is paid
				o := r
				o.KSeFNumber, o.Number = fmt.Sprintf("%s-%d", r.KSeFNumber, i), fmt.Sprintf("FV/%d/11/2026", i+2)
				o.Seller.Name = []string{"Hurtownia Beta", "Biuro Gamma", "Serwis Delta", "Media Epsilon"}[i]
				j, _ := json.Marshal(o)
				w.Office.SaveReceived(w.company.ID, o.KSeFNumber, j)
				day := time.Now().AddDate(0, 0, days).Format(time.DateOnly)
				w.Office.SaveReceivedXML(w.company.ID, o.KSeFNumber, due.ReplaceAll(sent.XML, []byte("<Termin>"+day+"</Termin>")))
				if days == -20 {
					w.Office.MarkPaid(w.company.ID, o.KSeFNumber, true)
				}
			}
			w.fetched = map[int64]string{w.company.ID: ""} // not asked: KSeF has none for it
			w.stack.SetVisibleChildName("received")
			w.refresh()
		},
		func() {
			shot("23-received")
			all, _ := w.Office.Received(w.company.ID)
			page := coreglib.InternObject(w.lists["received"].Child()).Native()
			w.markPaid(w.company, all[1], true) // the page stays as it is, only the list changes
			if now := coreglib.InternObject(w.lists["received"].Child()).Native(); now != page {
				t.Error("marking paid built the page again")
			}
			w.markPaid(w.company, all[1], false)
			w.showReceived(w.company, all[0])
		},
		func() {
			shot("23-received-one")
			for d := w.VisibleDialog(); d != nil; d = w.VisibleDialog() {
				d.ForceClose()
			}
			w.Office.SaveSetting("theme", "dark")
			setTheme("dark")
			w.settings()
		},
		func() {
			shot("24-settings-dark")
			if v, err := w.Office.Setting("theme"); v != "dark" {
				t.Error(v, err)
			}
			setTheme("light")
		},
		func() {
			shot("25-settings-light")
			for d := w.VisibleDialog(); d != nil; d = w.VisibleDialog() {
				d.ForceClose()
			}
			// invented invoices over two years, in three currencies
			names := []string{"Alfa Software Ltd", "Beta Consulting GmbH", "Gamma sp. z o.o.", "Delta Inc."}
			currency := []string{"GBP", "EUR", "PLN", "USD"}
			for m := 0; m < 23; m++ {
				day := time.Date(2025, time.January, 15, 0, 0, 0, 0, time.UTC).AddDate(0, m, 0).Format(time.DateOnly)
				for k := 0; k < 1+m%3; k++ {
					c := (m + k) % 4
					net := invoice.Amount((300000 + m*15000 + k*120000) / (1 + c%2))
					w.Office.SaveImported(&invoice.Invoice{CompanyID: w.company.ID, Status: invoice.Imported, Kind: invoice.Regular,
						Number: fmt.Sprintf("%s/%d", day, k), IssueDate: day, Currency: currency[c], Buyer: invoice.Client{Name: names[c]},
						Lines:   []invoice.Line{{Name: []string{"Programowanie", "Konsultacje", "Utrzymanie systemu"}[k%3], Quantity: "1", Price: net.String(), Rate: "np I"}},
						Archive: &invoice.Archive{Net: net, Gross: net}})
				}
			}
			w.stack.SetVisibleChildName("stats")
		},
		func() {
			hoverForTests(560, 120)
		},
		func() {
			shot("26-stats")
			if w.statsKind != stats.Months12 {
				t.Errorf("period %q", w.statsKind)
			}
			w.statsArrows[0].Activate() // as a click, which a button does a moment later
		},
		func() {
			shot("26-stats-back")
			if got := w.statsEnd.Format("2006-01"); got != "2025-12" {
				t.Error("back went to", got)
			}
			w.statsArrows[1].Activate()
		},
		func() {
			if got := w.statsEnd.Format("2006-01"); got != "2026-12" {
				t.Error("next went to", got)
			}
			w.statsKind, w.statsEnd = stats.Year, time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC)
			w.refresh()
		},
		func() {
			shot("27-stats-2025")
			w.lists["stats"].Child().(*gtk.ScrolledWindow).VAdjustment().SetValue(900)
		},
		func() {
			shot("28-stats-lists")
			w.statsKind = stats.Months12
			w.Office.SaveSetting("stats-inflation", "on")
			w.refresh()
		},
		func() {
			shot("29-stats-inflation")
			w.statsKind = stats.AllYears
			w.Office.SaveSetting("stats-currency", "EUR")
			w.Office.SaveSetting("stats-inflation", "")
			setTheme("dark")
			w.refresh()
		},
		func() { shot("30-stats-all-eur-dark"); w.statsKind = stats.Months12; w.refresh() },
		func() { shot("31-stats-12-dark"); setTheme("light"); app.Quit() },
	}
	app.ConnectActivate(func() {
		w = New(app, office.New(s))
		w.Present()
		i := 0
		var next func()
		next = func() {
			if i == len(steps) {
				return
			}
			i++
			steps[i-1]()
			wait := uint(1200)
			if i == 1 || i == 19 || i >= len(steps)-9 { // KSeF answers, NBP's rates come
				wait = 12000
			}
			glib.TimeoutAdd(wait, func() bool { next(); return false })
		}
		glib.TimeoutAdd(1500, func() bool { next(); return false })
	})
	time.AfterFunc(4*time.Minute, func() { panic("the app hangs") })
	app.Run(nil)
}
