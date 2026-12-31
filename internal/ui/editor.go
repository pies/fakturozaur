package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"faktury/internal/invoice"
)

// editor changes a draft or a template. A template saves by itself, a draft when asked to.
type editor struct {
	w    *Window
	inv  *invoice.Invoice
	tpl  *invoice.Template // nil for a draft
	page *adw.NavigationPage

	timer       glib.SourceHandle
	dirty       bool
	gone        bool // deleted or sent
	lines       *gtk.Box
	nets        []*gtk.Label
	names       []*productPicker
	amounts     []*gtk.Entry
	sums        *gtk.Label
	exempt      *adw.EntryRow
	reverse     *adw.SwitchRow
	split       *adw.SwitchRow
	days        *adw.SpinRow
	account     *adw.ComboRow
	showAccount func()
	buyer       *adw.ActionRow
	lang        *adw.ComboRow
	sale        *adw.ActionRow

	view   *adw.ToolbarView
	back   *gtk.Button
	states []string // as JSON, before each change
	state  string   // as it was at the last step
	saved  string   // a draft as it is in the database
	keep   *gtk.Button
	copy   *backup // of a draft
}

func (w *Window) edit(inv *invoice.Invoice, tpl *invoice.Template) {
	e := &editor{w: w, inv: inv, tpl: tpl}
	name := "Nowa faktura"
	if tpl != nil {
		e.inv, name = &tpl.Invoice, "Szablon"
	} else if inv.ID != 0 {
		name = title(inv)
	}
	inv = e.inv
	w.Office.Seal() // a new step to undo
	e.saved = e.json()
	if tpl == nil {
		k := key("draft", inv.ID)
		if inv.ID == 0 {
			k += ":" + strconv.FormatInt(inv.CompanyID, 10)
		}
		e.copy = w.keep(k, func() any { return json.RawMessage(e.json()) }, func(j []byte) error {
			i := invoice.Invoice{ID: inv.ID, CompanyID: inv.CompanyID, Status: inv.Status, Number: inv.Number}
			err := json.Unmarshal(j, &i)
			if err == nil {
				*inv = i
			}
			return err
		})
	}
	e.state = e.json()
	head := adw.NewHeaderBar()
	if tpl == nil {
		head.PackEnd(button("Wyślij do KSeF", e.send, "suggested-action"))
		label := "Zapisz szkic"
		if inv.ID == 0 {
			label = "Zapisz jako szkic"
		}
		e.keep = button(label, func() {
			if e.save() {
				e.gone = true
				w.nav.Pop()
				w.toast("Zapisano szkic")
			}
		})
		head.PackEnd(e.keep)
		head.PackEnd(button("Podgląd", func() { w.openPDF(e.inv) }))
		if inv.Corrected == nil {
			head.PackEnd(iconButton("view-refresh-symbolic", "Zapisz jako szablon", func() { w.makeTemplate(e.inv) }))
		}
	}
	head.PackEnd(iconButton("user-trash-symbolic", "Usuń", e.delete))
	e.back = iconButton("edit-undo-symbolic", "Cofnij ("+undoKey+")", e.undo)
	e.back.SetSensitive(false)
	head.PackEnd(e.back)

	e.view = adw.NewToolbarView()
	e.view.AddTopBar(head)
	e.build()
	w.editor = e
	e.page = adw.NewNavigationPage(e.view, name)
	onUndoKey(e.page, true, e.undo)
	e.page.ConnectHiding(func() {
		if tpl != nil {
			e.save()
		} else if e.gone {
			e.copy.drop()
		} else {
			e.copy.stop()
		}
		w.dropToast() // its undo was for this page
	})
	if tpl == nil { // leaving asks about the changes
		e.page.SetCanPop(false)
		head.SetShowBackButton(false)
		head.PackStart(iconButton("go-previous-symbolic", "Wróć", func() { e.leave(func() { w.nav.Pop() }) }))
		keys := gtk.NewEventControllerKey()
		keys.ConnectKeyPressed(func(key, _ uint, state gdk.ModifierType) bool {
			if key == gdk.KEY_Escape || key == gdk.KEY_Left && state&gdk.AltMask != 0 {
				e.leave(func() { w.nav.Pop() })
				return true
			}
			return false
		})
		e.page.AddController(keys)
	}
	w.nav.Push(e.page)
}

// build makes the page below the header.
func (e *editor) build() {
	w, inv, tpl := e.w, e.inv, e.tpl
	e.split = nil // update waits for it
	var groups []gtk.Widgetter
	if tpl == nil {
		number := ""
		if all, err := w.Office.DraftNumbers(inv.CompanyID, inv); err == nil {
			number = all[inv.ID]
		}
		if number == "" { // one in the archive
			number, _ = w.Office.SuggestNumber(inv)
		}
		if number != "" {
			g := group("")
			r := property("Numer faktury, nadawany przy wysyłce", number)
			r.SetTooltipText("Numer i datę wystawienia faktura dostaje przy wysyłce do KSeF. W oknie wysyłki możesz zmienić numer.")
			g.Add(r)
			groups = append(groups, g)
		}
		if inv.Delivery.Error != "" {
			g := group("")
			r := row("Ostatnia wysyłka się nie udała", inv.Delivery.Error)
			r.AddCSSClass("error")
			g.Add(r)
			groups = append(groups, g)
		}
	} else {
		g := group("")
		g.Add(entry("Nazwa szablonu", tpl.Name, func(s string) { tpl.Name = s; e.changed() }))
		g.Add(spin("Dzień miesiąca, w którym powstaje szkic (0: na żądanie)", 0, 31, tpl.Day, func(n int) {
			tpl.Day = n
			tpl.LastRun = "" // if this month's day has passed, the next draft is for next month
			if n > 0 && tpl.Due(w.Office.Now()) {
				tpl.LastRun = w.Office.Now().Format("2006-01")
			}
			e.changed()
		}))
		g.SetDescription("W nazwach pozycji i uwagach możesz użyć {miesiąc}, {mm} i {rrrr}.")
		groups = append(groups, g)
	}

	who := group("Nabywca")
	e.buyer = link("", "", e.chooseBuyer)
	e.showBuyer()
	who.Add(e.buyer)
	groups = append(groups, who)
	if inv.Corrected != nil {
		groups = append(groups, e.correction())
	}
	groups = append(groups, e.positions(), e.payment())

	e.view.SetContent(column(wide, groups...))
	e.update()
}

func (e *editor) json() string {
	var v any = e.inv
	if e.tpl != nil {
		v = e.tpl
	}
	b, _ := json.Marshal(v) // it is also how they are saved, where an error shows
	return string(b)
}

// undo takes back the last change on this page.
func (e *editor) undo() {
	if !e.step() || len(e.states) == 0 || e.gone {
		return
	}
	last := len(e.states) - 1
	before := e.states[last]
	e.states = e.states[:last]
	var err error
	if e.tpl != nil {
		t := invoice.Template{ID: e.tpl.ID, CompanyID: e.tpl.CompanyID}
		if err = json.Unmarshal([]byte(before), &t); err == nil {
			t.Invoice.CompanyID = e.inv.CompanyID
			*e.tpl = t // e.inv is a part of it
		}
	} else {
		i := invoice.Invoice{ID: e.inv.ID, CompanyID: e.inv.CompanyID, Status: e.inv.Status}
		if err = json.Unmarshal([]byte(before), &i); err == nil {
			*e.inv = i
		}
	}
	if e.w.fail("Nie udało się cofnąć", err) {
		return
	}
	e.w.dropToast()
	at := 0.0
	old, _ := e.view.Content().(*gtk.ScrolledWindow)
	if old != nil {
		at = old.VAdjustment().Value()
	}
	e.build()
	if now, ok := e.view.Content().(*gtk.ScrolledWindow); ok {
		glib.TimeoutAdd(50, func() { now.VAdjustment().SetValue(at) })
	}
	e.state = before
	e.dirty = true
	if e.tpl != nil {
		e.save()
	}
	e.back.SetSensitive(len(e.states) > 0)
}

func (e *editor) showBuyer() {
	name, info := e.inv.Buyer.Name, clientInfo(&e.inv.Buyer)
	if name == "" {
		name, info = "Wybierz nabywcę", ""
	}
	e.buyer.SetTitle(name)
	e.buyer.SetSubtitle(info)
}

func (e *editor) chooseBuyer() {
	if e.inv.Corrected != nil {
		c := e.inv.Buyer
		e.w.form("Dane nabywcy po korekcie", "Zapisz", func() error {
			if err := c.Check(); err != nil {
				return err
			}
			e.inv.Buyer = c
			e.showBuyer()
			e.changed()
			return nil
		}, clientFields(&c, true))
		return
	}
	e.w.pickClient(func(c *invoice.Client) {
		e.inv.Buyer = *c
		e.showBuyer()
		for i, l := range invoice.Languages { // the client's usual one
			if l.Code == c.Language {
				e.lang.SetSelected(uint(i))
			}
		}
		e.changed()
	})
}

func (e *editor) correction() gtk.Widgetter {
	k := e.inv.Corrected
	g := group("Korekta do " + k.Number)
	g.SetDescription("Zmień poniższe pozycje tak, jak powinny wyglądać po korekcie. Żeby cofnąć sprzedaż, ustaw ilość 0.")
	g.Add(entry("Przyczyna korekty", k.Reason, func(s string) { k.Reason = s; e.changed() }))
	effects := []string{"", "1", "2", "3"}
	g.Add(choice("Ujęcie w ewidencji VAT", []string{"Nie podawaj", "W dacie faktury pierwotnej", "W dacie korekty", "W innej dacie"},
		slices.Index(effects, k.Effect), func(i int) { k.Effect = effects[i]; e.changed() }))
	return g
}

func (e *editor) positions() gtk.Widgetter {
	g := group("Pozycje")
	more := button("", e.addLine, "flat")
	label := adw.NewButtonContent()
	label.SetIconName("list-add-symbolic")
	label.SetLabel("Dodaj pozycję")
	more.SetChild(label)
	g.SetHeaderSuffix(more)
	e.lines = gtk.NewBox(gtk.OrientationVertical, 6)
	g.Add(e.lines)
	e.sums = gtk.NewLabel("")
	e.sums.SetXAlign(1)
	e.sums.SetJustify(gtk.JustifyRight)
	e.sums.SetMarginTop(12)
	e.sums.AddCSSClass("numeric")
	g.Add(e.sums)
	e.drawLines()
	return g
}

func (e *editor) drawLines() {
	for c := e.lines.FirstChild(); c != nil; c = e.lines.FirstChild() {
		e.lines.Remove(c)
	}
	e.nets, e.names, e.amounts = nil, nil, nil
	for i := range e.inv.Lines {
		l := &e.inv.Lines[i]
		box := gtk.NewBox(gtk.OrientationHorizontal, 6)
		box.SetVAlign(gtk.AlignStart)
		field := func(hint, text string, chars int, set func(*gtk.Entry)) *gtk.Entry {
			x := gtk.NewEntry()
			x.SetPlaceholderText(hint)
			x.SetTooltipText(hint)
			x.SetText(text)
			x.SetWidthChars(chars)
			x.SetMaxWidthChars(chars)
			x.ConnectChanged(func() { set(x); e.changed() })
			box.Append(x)
			return x
		}
		number := func(to *string, decimals int) func(*gtk.Entry) {
			return func(x *gtk.Entry) {
				s, err := invoice.ParseDecimal(x.Text(), decimals)
				if x.RemoveCSSClass("error"); err != nil {
					x.AddCSSClass("error")
					s = x.Text() // Check refuses it
				}
				*to = s
			}
		}
		name := e.w.pickProduct(l.Name, &e.inv.Buyer, func(p *invoice.Product) { e.setProduct(i, p) })
		e.names = append(e.names, name)
		amount := field("Ilość", invoice.PolishNumber(l.Quantity), 6, number(&l.Quantity, 6))
		amount.SetAlignment(1)
		e.amounts = append(e.amounts, amount)
		// The unit and the rate come with the product. Only the price may be different here.
		fixed := func(text, tip string, width int) {
			x := gtk.NewLabel(text)
			x.SetTooltipText(tip)
			x.SetSizeRequest(width, -1)
			x.SetXAlign(0)
			x.SetEllipsize(pango.EllipsizeEnd)
			x.AddCSSClass("dim-label")
			box.Append(x)
		}
		unit, rate := l.Unit, invoice.FindRate(l.Rate)
		if l.Name == "" { // no product yet
			unit, rate.Label = "", ""
		}
		fixed(unit, "Jednostka, z produktu", 50)
		cost := field("Cena netto", price(l.Price), 9, number(&l.Price, 8))
		cost.SetAlignment(1)
		cost.SetHExpand(e.w.narrow)
		fixed(rate.Label, "Stawka VAT, z produktu: "+rate.Hint, 64)
		net := gtk.NewLabel("")
		net.SetSizeRequest(100, -1)
		net.SetXAlign(1)
		net.AddCSSClass("numeric")
		e.nets = append(e.nets, net)
		box.Append(net)
		box.Append(iconButton("list-remove-symbolic", "Usuń pozycję", func() { e.removeLine(i) }))
		line := gtk.NewBox(gtk.OrientationHorizontal, 6)
		if e.w.narrow { // the name above the rest
			line.SetOrientation(gtk.OrientationVertical)
			line.SetMarginBottom(12)
		}
		line.Append(name)
		line.Append(box)
		e.lines.Append(line)
	}
	e.update()
}

// addLine asks for the product of a new line, or of the last one if it has none.
func (e *editor) addLine() {
	if n := len(e.inv.Lines); n == 0 || e.inv.Lines[n-1].Name != "" {
		e.mark()
		e.inv.Lines = append(e.inv.Lines, e.w.blankLine())
		e.drawLines()
		e.changed()
	}
	last := e.names[len(e.names)-1]
	last.GrabFocus() // scrolls to it
	glib.TimeoutAdd(50, func() bool {
		if last.Mapped() {
			last.Popup()
		}
		return false
	})
}

// setProduct puts a product on a line, which keeps its quantity.
func (e *editor) setProduct(i int, p *invoice.Product) {
	if i >= len(e.inv.Lines) {
		return
	}
	e.mark() // so that this is a step of its own
	l := &e.inv.Lines[i]
	l.Name, l.Unit, l.Price, l.Rate, l.PKWiU = p.Name, p.Unit, p.Price, p.Rate, p.PKWiU
	e.changed()
	glib.IdleAdd(func() { // not while the list handles its click
		e.drawLines()
		if i < len(e.amounts) {
			e.amounts[i].GrabFocus()
		}
	})
}

func (e *editor) removeLine(i int) {
	e.mark() // so that this is a step of its own
	e.inv.Lines = slices.Delete(e.inv.Lines, i, i+1)
	glib.IdleAdd(e.drawLines) // not while the button handles its click
	e.changed()
	e.mark()
	e.w.toastUndo("Usunięto pozycję", e.undo)
}

func price(s string) string {
	if s == "" {
		return ""
	}
	return invoice.PolishNumber(s)
}

func (e *editor) payment() gtk.Widgetter {
	inv := e.inv
	g := group("Szczegóły")
	e.lang = languageRow(inv.Language, func(s string) { inv.Language = s; e.changed() })
	g.Add(e.lang)
	if inv.Corrected == nil {
		if e.tpl == nil {
			e.sale = dateRow("Data sprzedaży", "Dzień wysyłki", e.w.Office.Now(), inv.SaleDate, func(s string) { inv.SaleDate = s; e.changed() })
			g.Add(e.sale)
		}
		g.Add(choice("Waluta", currencies, slices.Index(currencies, inv.Currency), func(i int) {
			inv.Currency = currencies[i]
			if a := e.w.companyOf(inv).AccountFor(inv); a != nil && a.Currency != inv.Currency {
				inv.Account = "" // the first one in the new currency
			}
			e.showAccount()
			e.changed()
		}))
	}
	var forms []string
	at := 0
	for i, f := range invoice.PaymentForms {
		forms = append(forms, f.Label)
		if f.Code == inv.PaymentForm {
			at = i
		}
	}
	g.Add(choice("Forma płatności", forms, at, func(i int) { inv.PaymentForm = invoice.PaymentForms[i].Code; e.changed() }))
	e.days = spin("Termin płatności w dniach od wystawienia", 0, 365, inv.PaymentDays, func(n int) { inv.PaymentDays = n; e.changed() })
	g.Add(e.days)
	g.Add(e.accountRow())
	e.exempt = entry("Podstawa zwolnienia z VAT, np. art. 113 ust. 1 ustawy o VAT", inv.ExemptionBasis, func(s string) { inv.ExemptionBasis = s; e.changed() })
	g.Add(e.exempt)
	e.reverse = toggle("Odwrotne obciążenie", "Podatek rozlicza nabywca w swoim kraju", inv.ReverseCharge, func(b bool) { inv.ReverseCharge = b; e.changed() })
	g.Add(e.reverse)
	e.split = toggle("Mechanizm podzielonej płatności", "Obowiązkowy powyżej 15 000 zł dla towarów i usług z załącznika 15", inv.SplitPayment, func(b bool) { inv.SplitPayment = b; e.changed() })
	g.Add(e.split)
	g.Add(entry("Uwagi na fakturze", inv.Notes, func(s string) { inv.Notes = s; e.changed() }))
	return g
}

// accountRow chooses the seller's account that the buyer pays to.
func (e *editor) accountRow() *adw.ComboRow {
	inv := e.inv
	accounts := e.w.companyOf(inv).Accounts
	var labels []string // the name, and in the list also the number
	for _, a := range accounts {
		name := a.Currency
		if a.Bank != "" {
			name += " · " + a.Bank
		}
		labels = append(labels, name+"\n"+spaced(a.Number))
	}
	row := adw.NewComboRow()
	row.SetTitle("Rachunek do wpłaty")
	row.SetModel(gtk.NewStringList(labels))
	row.SetFactory(&accountLabels(true).ListItemFactory)
	row.SetListFactory(&accountLabels(false).ListItemFactory)
	showing := false
	e.showAccount = func() {
		showing = true
		defer func() { showing = false }()
		a := e.w.companyOf(inv).AccountFor(inv)
		i := slices.IndexFunc(accounts, func(b invoice.Account) bool { return a != nil && b.Number == a.Number })
		switch {
		case i >= 0:
			row.SetSelected(uint(i))
			row.SetSubtitle(spaced(a.Number))
		case inv.Account != "":
			row.SetSelected(gtk.INVALID_LIST_POSITION)
			row.SetSubtitle("Wybranego rachunku nie ma już w danych firmy, wybierz inny")
		default:
			row.SetSelected(gtk.INVALID_LIST_POSITION)
			row.SetSubtitle("Firma nie ma rachunku w " + inv.Currency + ", wybierz inny albo dodaj go w danych firmy")
		}
	}
	row.NotifyProperty("selected", func() {
		i := int(row.Selected())
		if showing || i < 0 || i >= len(accounts) {
			return
		}
		inv.Account = accounts[i].Number
		if first := e.w.companyOf(inv).Account(inv.Currency); first != nil && first.Number == inv.Account {
			inv.Account = "" // so that it follows a change in the company's data
		}
		row.SetSubtitle(spaced(accounts[i].Number))
		e.changed()
	})
	e.account = row
	e.showAccount()
	return row
}

// accountLabels shows the accounts of accountRow: in the row only the name, in the list
// the number under it.
func accountLabels(short bool) *gtk.SignalListItemFactory {
	f := gtk.NewSignalListItemFactory()
	f.ConnectSetup(func(o *coreglib.Object) {
		l := gtk.NewLabel("")
		l.SetXAlign(0)
		if short {
			l.SetEllipsize(pango.EllipsizeEnd)
		}
		o.Cast().(*gtk.ListItem).SetChild(l)
	})
	f.ConnectBind(func(o *coreglib.Object) {
		item := o.Cast().(*gtk.ListItem)
		name, number, _ := strings.Cut(item.Item().Cast().(*gtk.StringObject).String(), "\n")
		l := item.Child().(*gtk.Label)
		if short {
			l.SetText(name)
		} else {
			l.SetMarkup(html.EscapeString(name) + "\n<small>" + html.EscapeString(number) + "</small>")
		}
	})
	return f
}

// spaced writes an account number in groups of four digits.
func spaced(account string) string {
	first := 4
	if strings.Trim(account, "0123456789") == "" {
		first = 2
	}
	if len(account) <= first {
		return account
	}
	out := account[:first]
	for rest := account[first:]; rest != ""; {
		n := min(4, len(rest))
		out += " " + rest[:n]
		rest = rest[n:]
	}
	return out
}

// update shows the sums, and the fields that the rates need.
func (e *editor) update() {
	if e.split == nil { // not built yet
		return
	}
	inv := e.inv
	for i, n := range e.nets {
		if i < len(inv.Lines) {
			n.SetText(inv.Lines[i].Net().Polish())
		}
	}
	t := inv.Totals()
	text := fmt.Sprintf("Netto %s   VAT %s\nRazem %s %s", t.Net.Polish(), t.VAT.Polish(), t.Gross.Polish(), inv.Currency)
	if inv.Corrected != nil {
		text = fmt.Sprintf("Po korekcie %s %s\nZmiana %s %s", inv.After().Gross.Polish(), inv.Currency, t.Gross.Polish(), inv.Currency)
	}
	if inv.NeedsRate() {
		text += "\nVAT przeliczy się na złote po kursie NBP przy wysyłce"
	} else if inv.ShowsRate() {
		text += "\nKurs NBP faktura dostanie przy wysyłce"
	}
	e.sums.SetText(text)
	e.exempt.SetVisible(inv.Uses("zw"))
	e.reverse.SetVisible(inv.Uses("np I"))
	e.split.SetVisible(inv.Uses("23", "8", "5") || inv.SplitPayment)
	e.days.SetVisible(inv.PaymentForm == "6")
	e.account.SetVisible(inv.PaymentForm == "6" && len(e.w.companyOf(inv).Accounts) > 0)
}

// changed saves a moment after the last change.
func (e *editor) changed() {
	e.dirty = true
	e.back.SetSensitive(true)
	e.w.dropToast() // its undo was for an older change
	e.update()
	if e.timer != 0 {
		glib.SourceRemove(e.timer)
	}
	e.timer = glib.TimeoutAdd(800, func() bool {
		e.timer = 0
		e.mark()
		return false
	})
}

// mark ends a step to undo: a template is saved then, a draft only remembers it.
func (e *editor) mark() {
	if e.tpl != nil {
		e.save()
	} else {
		e.step()
	}
}

// step makes the changes so far one step to undo. It returns true, to be used as save.
func (e *editor) step() bool {
	if e.timer != 0 {
		glib.SourceRemove(e.timer)
		e.timer = 0
	}
	if now := e.json(); now != e.state {
		e.states = append(e.states, e.state)
		e.state = now
	}
	return true
}

// save writes down what changed. It returns false if it can't.
func (e *editor) save() bool {
	e.step()
	if e.gone {
		return true
	}
	var err error
	if e.tpl != nil {
		if !e.dirty {
			return true
		}
		err = e.w.Office.RecordEdit("Zmieniono szablon "+e.tpl.Name, func() error { return e.w.Office.SaveTemplate(e.tpl) })
		e.dirty = err != nil
	} else {
		if e.inv.ID != 0 && e.state == e.saved {
			return true
		}
		label := "Zmieniono szkic dla "
		if e.inv.ID == 0 {
			label = "Utworzono szkic dla "
		}
		err = e.w.Office.RecordEdit(strings.TrimSuffix(label+e.inv.Buyer.Name, " dla "), func() error { return e.w.Office.SaveDraft(e.inv) })
		if err == nil {
			e.saved = e.state
			e.keep.SetLabel("Zapisz szkic")
			e.copy.key = key("draft", e.inv.ID)
			e.copy.saved(e.saved)
		}
	}
	return !e.w.fail("Nie udało się zapisać", err)
}

// unsaved is whether a draft has changes that are not in the database.
func (e *editor) unsaved() bool {
	e.step()
	return e.tpl == nil && !e.gone && e.state != e.saved
}

// leave asks what to do with the changes of a draft, and then goes.
func (e *editor) leave(goes func()) {
	if !e.unsaved() {
		goes()
		return
	}
	text := "Zmiany w szkicu nie są zapisane."
	if e.inv.ID == 0 {
		text = "Nowy szkic nie jest zapisany."
	}
	e.w.askToSave(text, e.save, func() {
		e.gone = true
		e.copy.drop()
		goes()
	})
}

func (e *editor) delete() {
	w := e.w
	if e.tpl != nil && !e.save() { // so that undo brings everything back
		return
	}
	label, f := "", func() error { return nil }
	if e.tpl != nil && e.tpl.ID != 0 {
		label, f = "Usunięto szablon "+e.tpl.Name, func() error { return w.Office.DeleteTemplate(e.tpl.ID) }
	} else if e.tpl == nil && e.inv.ID != 0 {
		label, f = strings.TrimSuffix("Usunięto szkic dla "+e.inv.Buyer.Name, " dla "), func() error { return w.Office.DeleteDraft(e.inv.ID) }
	}
	if w.fail("Nie udało się usunąć", w.Office.Record(label, f)) {
		return
	}
	e.gone = true
	w.nav.Pop()
	if label != "" {
		w.toastUndo(label, w.undo)
	}
}

// send asks for the number and sends the draft.
func (e *editor) send() {
	w, inv := e.w, e.inv
	if !e.save() || w.fail("Uzupełnij fakturę", inv.Check(w.Office.Now().Format(time.DateOnly))) {
		return
	}
	number, err := w.Office.SuggestNumber(inv)
	if w.fail("Nie udało się nadać numeru", err) {
		return
	}
	t := inv.Totals()
	text := fmt.Sprintf("%s\n%s %s\n\nFaktura dostanie dzisiejszą datę. Po przyjęciu przez KSeF nie można jej zmienić ani usunąć, tylko skorygować.",
		inv.Buyer.Name, t.Gross.Polish(), inv.Currency)
	if w.company.Env == invoice.Test {
		text = fmt.Sprintf("%s\n%s %s\n\nTo wysyłka testowa, bez skutków prawnych.", inv.Buyer.Name, t.Gross.Polish(), inv.Currency)
	}
	w.ask("Wysłać do KSeF?", text, "Wyślij", boxed(entry("Numer faktury", number, func(s string) { number = s })), func() { e.deliver(number) })
}

func (e *editor) deliver(number string) {
	w := e.w
	var got *invoice.Invoice
	w.busy("Wysyłam do KSeF…", func() (err error) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		got, err = w.Office.Send(ctx, e.inv.ID, number)
		return err
	}, func(err error) {
		if got == nil || got.Status == invoice.Draft {
			w.fail("Faktura nie została wystawiona", err)
			return
		}
		e.gone = true
		w.Office.ForgetInvoice(got.ID)
		w.nav.Pop()
		w.show(got)
		if got.Status == invoice.Accepted {
			w.toast("KSeF przyjął fakturę " + got.Number)
		}
		w.fail("Wysyłka nie jest potwierdzona", err)
	})
}

func (w *Window) makeTemplate(inv *invoice.Invoice) {
	t := &invoice.Template{CompanyID: inv.CompanyID, Name: inv.Buyer.Name, Invoice: *inv.Copy()}
	if t.Name == "" {
		t.Name = "Nowy szablon"
	}
	if !w.fail("Nie udało się zapisać szablonu", w.Office.Record("Utworzono szablon "+t.Name, func() error { return w.Office.SaveTemplate(t) })) {
		w.edit(nil, t)
	}
}
