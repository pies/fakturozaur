// Package ui is the app's window.
package ui

import (
	"context"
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
	"faktury/internal/office"
	"faktury/internal/store"
)

// Window is the only window.
type Window struct {
	*adw.ApplicationWindow
	Office *office.Office

	toasts      *adw.ToastOverlay
	nav         *adw.NavigationView
	stack       *adw.ViewStack
	banner      *adw.Banner
	searches    map[string]string // what each list is searched for
	sorts       map[string]sorted // and how it is sorted
	lists       map[string]*adw.Bin
	dialogs     []*adw.Dialog
	last        *adw.Toast
	back        *gtk.Button // undoes the last change
	narrow      bool
	editor      *editor        // the last one that was opened
	statsKind   string         // the kind of period chosen last
	statsEnd    time.Time      // and the month it ends
	statsArrows [2]*gtk.Button // back and next, for the tests

	companies  []*invoice.Company // also those in the archive
	unfolded   map[string]bool    // the archives that are open
	company    *invoice.Company
	companyTab *adw.ViewStackPage // named after the company
	fetched    map[int64]string   // companies whose received invoices were asked for, and what came of it
	paidShown  func(*office.Got)  // shows a change of a received invoice's payment without building the page again
}

// New makes the window.
func New(app *adw.Application, o *office.Office) *Window {
	w := &Window{ApplicationWindow: adw.NewApplicationWindow(&app.Application), Office: o, lists: map[string]*adw.Bin{}, unfolded: map[string]bool{}, searches: map[string]string{}, sorts: map[string]sorted{}}
	w.SetTitle("Fakturozaur")
	w.SetIconName("local.pies.Faktury")
	w.SetDefaultSize(1200, 800)
	w.SetSizeRequest(600, 400)
	style()
	theme, err := o.Setting("theme")
	w.fail("Nie udało się odczytać ustawień", err)
	setTheme(theme)

	w.stack = adw.NewViewStack()
	for _, p := range [][3]string{{"companies", "Firmy", "user-home-symbolic"},
		{"invoices", "Faktury", "x-office-document-symbolic"}, {"received", "Otrzymane", "mail-inbox-symbolic"}, {"clients", "Klienci", "system-users-symbolic"},
		{"products", "Produkty", "view-list-symbolic"},
		{"templates", "Szablony", "view-refresh-symbolic"}, {"stats", "Statystyki", icon("chart", "x-office-spreadsheet-symbolic")}} {
		w.lists[p[0]] = adw.NewBin()
		page := w.stack.AddTitledWithIcon(w.lists[p[0]], p[0], p[1], p[2])
		if p[0] == "companies" {
			w.companyTab = page
		}
	}
	w.stack.SetVisibleChildName("invoices")
	w.stack.NotifyProperty("visible-child-name", w.refresh)
	tabs := w.switcher()
	head := adw.NewHeaderBar()
	head.SetTitleWidget(tabs)
	head.PackStart(iconButton("emblem-system-symbolic", "Ustawienia", w.settings))
	w.back = iconButton("edit-undo-symbolic", "", w.undo)
	head.PackEnd(w.back)
	w.banner = adw.NewBanner("")
	w.banner.ConnectButtonClicked(func() { w.access(w.company) })
	view := adw.NewToolbarView()
	view.AddTopBar(head)
	view.AddTopBar(w.banner)
	view.SetContent(w.stack)
	bottom := adw.NewViewSwitcherBar()
	bottom.SetStack(w.stack)
	view.AddBottomBar(bottom)
	fit := func(small, narrow bool) {
		tabs.SetVisible(!small)
		bottom.SetReveal(small)
		if w.narrow != narrow {
			w.narrow = narrow
			if w.editor != nil {
				w.editor.drawLines()
			}
		}
	}
	for _, b := range []struct { // the last one that fits counts
		width  string
		narrow bool
	}{{"max-width: 1060sp", false}, {"max-width: 800sp", true}} {
		p := adw.NewBreakpoint(adw.BreakpointConditionParse(b.width))
		p.ConnectApply(func() { fit(true, b.narrow) })
		p.ConnectUnapply(func() { fit(false, false) })
		w.AddBreakpoint(p)
	}

	onUndoKey(view, false, w.undo)

	w.nav = adw.NewNavigationView()
	w.nav.Add(adw.NewNavigationPageWithTag(view, "Fakturozaur", "home"))
	w.nav.ConnectPopped(func(*adw.NavigationPage) { w.refresh(); w.showUndo() })
	w.toasts = adw.NewToastOverlay()
	w.toasts.SetChild(w.branded(w.nav))
	w.SetContent(w.toasts)

	outside := gtk.NewGestureClick() // a click beside a dialog closes it
	outside.SetPropagationPhase(gtk.PhaseCapture)
	outside.ConnectPressed(func(_ int, x, y float64) {
		d := w.VisibleDialog()
		if d == nil {
			return
		}
		sheet := sheetOf(d)
		if sheet == nil {
			return
		}
		b, ok := gtk.BaseWidget(sheet).ComputeBounds(w)
		if !ok {
			return
		}
		fx, fy := float32(x), float32(y)
		if fx < b.X() || fy < b.Y() || fx > b.X()+b.Width() || fy > b.Y()+b.Height() {
			outside.SetState(gtk.EventSequenceClaimed)
			d.Close() // the same as Esc: a form with changes asks first
		}
	})
	w.AddController(outside)
	w.ConnectCloseRequest(func() bool { // not with a draft that is not saved
		if e := w.editor; e != nil && w.nav.VisiblePage() == e.page && e.unsaved() {
			e.leave(w.Close)
			return true
		}
		return false
	})
	w.showUndo()
	w.reload()
	w.daily()
	glib.TimeoutAdd(60*60*1000, func() bool { w.daily(); return true })
	w.checkUnfinished()
	w.restore()
	return w
}

// daily makes the drafts of the month that are due.
func (w *Window) daily() {
	n, err := w.Office.RunTemplates()
	if w.fail("Nie udało się utworzyć szkiców z szablonów", err) || n == 0 {
		return
	}
	w.toast(fmt.Sprintf("Nowe szkice z szablonów: %d", n))
	w.refresh()
}

// checkUnfinished asks KSeF about invoices whose sending was cut off.
func (w *Window) checkUnfinished() {
	l, err := w.Office.Unfinished()
	if err != nil || len(l) == 0 {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		for _, i := range l {
			w.Office.Check(ctx, i.ID) // the list shows how it went
		}
		glib.IdleAdd(w.refresh)
	}()
}

// reload reads the companies again.
func (w *Window) reload() {
	all, err := w.Office.Companies()
	if w.fail("Nie udało się odczytać bazy", err) {
		return
	}
	w.inOrder(all)
	old := w.company
	w.companies, w.company = all, nil
	var chosen int64 // the one chosen last, also in an earlier run
	if old != nil {
		chosen = old.ID
	} else if v, _ := w.Office.Setting("company"); v != "" {
		chosen, _ = strconv.ParseInt(v, 10, 64)
	}
	for _, c := range all {
		if !c.Hidden && (w.company == nil || c.ID == chosen) {
			w.company = c
		}
		if !c.Hidden && c.ID == chosen {
			break
		}
	}
	w.companyTab.SetTitle("Firmy")
	if w.company != nil {
		w.companyTab.SetTitle(cut(w.company.ShortName(), 30))
	}
	w.refresh()
}

// cut shortens s to n letters.
func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// sheetOf is the part of a dialog that shows: the dialog itself covers the window.
func sheetOf(x gtk.Widgetter) gtk.Widgetter {
	b := gtk.BaseWidget(x)
	if b.CSSName() == "sheet" && b.Visible() {
		return x
	}
	for c := b.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if s := sheetOf(c); s != nil {
			return s
		}
	}
	return nil
}

// draggable lets a company's row be dragged to another place in the list.
func (w *Window) draggable(r *adw.ActionRow, id int64) {
	handle := gtk.NewImageFromIconName("list-drag-handle-symbolic")
	handle.SetTooltipText("Przeciągnij, żeby zmienić kolejność")
	handle.AddCSSClass("dim-label")
	r.AddPrefix(handle)
	src := gtk.NewDragSource()
	src.SetActions(gdk.ActionMove)
	src.ConnectPrepare(func(x, y float64) *gdk.ContentProvider {
		return gdk.NewContentProviderForValue(coreglib.NewValue(id))
	})
	src.ConnectDragBegin(func(gdk.Dragger) {
		src.SetIcon(gtk.NewWidgetPaintable(r), 20, 20)
	})
	r.AddController(src)
	drop := gtk.NewDropTarget(coreglib.TypeInt64, gdk.ActionMove)
	drop.ConnectDrop(func(v *coreglib.Value, x, y float64) bool {
		moved, ok := v.GoValue().(int64)
		if !ok || moved == id {
			return false
		}
		w.reorder(moved, id, y > float64(r.Height())/2)
		return true
	})
	r.AddController(drop)
}

// reorder puts a company before another one, or after it.
func (w *Window) reorder(moved, at int64, after bool) {
	var ids []int64
	for _, c := range w.companies {
		if c.ID != moved {
			ids = append(ids, c.ID)
		}
	}
	i := slices.Index(ids, at)
	if after {
		i++
	}
	ids = slices.Insert(ids, i, moved)
	var order []string
	for _, id := range ids {
		order = append(order, strconv.FormatInt(id, 10))
	}
	w.fail("Nie udało się zapisać kolejności", w.Office.SaveSetting("company-order", strings.Join(order, ",")))
	w.reload()
}

// inOrder sorts the companies as they were dragged; the ones that never were come last.
func (w *Window) inOrder(all []*invoice.Company) {
	v, _ := w.Office.Setting("company-order")
	place := map[int64]int{}
	for i, s := range strings.Split(v, ",") {
		if id, err := strconv.ParseInt(s, 10, 64); err == nil {
			place[id] = i + 1
		}
	}
	slices.SortStableFunc(all, func(a, b *invoice.Company) int {
		pa, pb := place[a.ID], place[b.ID]
		if pa == 0 {
			pa = len(place) + 1
		}
		if pb == 0 {
			pb = len(place) + 1
		}
		return pa - pb
	})
}

// choose makes a company the one that issues invoices, also at the next start.
func (w *Window) choose(c *invoice.Company) {
	w.remember(c)
	w.toast("Wybrano firmę " + c.ShortName())
}

// remember selects a company, also for the next start.
func (w *Window) remember(c *invoice.Company) {
	w.Office.SaveSetting("company", strconv.FormatInt(c.ID, 10)) // at worst, the first one comes at the next start
	w.setCompany(c)
}

// setCompany selects a company.
func (w *Window) setCompany(c *invoice.Company) {
	w.company = c
	w.reload()
}

func (w *Window) createHere() {
	switch w.stack.VisibleChildName() {
	case "clients":
		w.editClient(&invoice.Client{IDKind: invoice.IDNIP, Country: "PL", Language: "pl"}, nil)
	case "products":
		w.editProduct(w.blankProduct(nil), nil)
	case "templates":
		w.edit(nil, &invoice.Template{CompanyID: w.company.ID, Name: "Nowy szablon", Invoice: *w.blank()})
	case "companies":
		w.editCompany(nil)
	default:
		w.edit(w.blank(), nil)
	}
}

func (w *Window) blank() *invoice.Invoice {
	c := w.company
	return &invoice.Invoice{CompanyID: c.ID, Status: invoice.Draft, Kind: invoice.Regular, Language: "pl", Currency: "PLN", PaymentForm: "6",
		PaymentDays: c.PaymentDays, ExemptionBasis: c.ExemptionBasis, Lines: []invoice.Line{w.blankLine()}}
}

func (w *Window) blankLine() invoice.Line {
	return invoice.Line{Quantity: "1", Unit: "szt.", Rate: w.company.DefaultRate}
}

// refresh shows the current page of the list again.
func (w *Window) refresh() {
	page := w.stack.VisibleChildName()
	bin := w.lists[page]
	if bin == nil {
		return
	}
	w.banner.SetRevealed(false)
	if w.company == nil && page == "companies" && len(w.companies) > 0 { // all in the archive
		bin.SetChild(w.companyList())
		return
	}
	if w.company == nil {
		bin.SetChild(w.welcome())
		return
	}
	if cr, err := w.Office.Credentials(w.company); err != nil || cr == nil {
		w.banner.SetTitle(html.EscapeString(w.company.Name) + " nie ma dostępu do KSeF")
		w.banner.SetButtonLabel("Ustaw")
		w.banner.SetRevealed(true)
	} else if w.company.Env == invoice.Test {
		w.banner.SetTitle("To firma testowa. Jej faktury nie mają mocy prawnej.")
		w.banner.SetButtonLabel("")
		w.banner.SetRevealed(true)
	}
	if old := scrollerIn(bin.Child()); old != nil { // stay at the same place
		at := old.VAdjustment().Value()
		defer func() {
			if now := scrollerIn(bin.Child()); now != nil && at > 0 {
				glib.TimeoutAdd(50, func() { now.VAdjustment().SetValue(at) })
			}
		}()
	}
	switch page {
	case "invoices":
		bin.SetChild(w.invoices())
	case "clients":
		bin.SetChild(w.clients())
	case "products":
		bin.SetChild(w.products())
	case "templates":
		bin.SetChild(w.templates())
	case "received":
		bin.SetChild(w.received())
	case "stats":
		bin.SetChild(w.statistics())
	case "companies":
		bin.SetChild(w.companyList())
	}
}

// switcher is the row of tabs. Libadwaita's makes them all as wide as the widest, so a long
// company name would spread all of them. Here the company's tab is as wide as its name, and the
// others as wide as the widest of them.
func (w *Window) switcher() *gtk.Box {
	box := gtk.NewBox(gtk.OrientationHorizontal, 4)
	box.AddCSSClass("tabs")
	same := gtk.NewSizeGroup(gtk.SizeGroupHorizontal)
	var all []*gtk.ToggleButton
	pages := w.stack.Pages()
	for i := uint(0); i < pages.NItems(); i++ {
		page := pages.Item(i).Cast().(*adw.ViewStackPage)
		content := adw.NewButtonContent()
		content.SetIconName(page.IconName())
		content.SetLabel(page.Title())
		page.NotifyProperty("title", func() { content.SetLabel(page.Title()) })
		b := gtk.NewToggleButton()
		b.SetChild(content)
		b.AddCSSClass("flat")
		if len(all) > 0 {
			b.SetGroup(all[0])
		}
		name := page.Name()
		b.SetActive(w.stack.VisibleChildName() == name)
		b.ConnectToggled(func() {
			if b.Active() {
				w.stack.SetVisibleChildName(name)
			}
		})
		if name != "companies" {
			same.AddWidget(b)
		}
		all = append(all, b)
		box.Append(b)
	}
	w.stack.NotifyProperty("visible-child-name", func() {
		for i, b := range all {
			if page := pages.Item(uint(i)).Cast().(*adw.ViewStackPage); page.Name() == w.stack.VisibleChildName() && !b.Active() {
				b.SetActive(true)
			}
		}
	})
	return box
}

// scrollerIn finds the first scrolled window in a page.
func scrollerIn(x gtk.Widgetter) *gtk.ScrolledWindow {
	if x == nil {
		return nil
	}
	if s, ok := x.(*gtk.ScrolledWindow); ok {
		return s
	}
	for c := gtk.BaseWidget(x).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if s := scrollerIn(c); s != nil {
			return s
		}
	}
	return nil
}

func empty(icon, title, text string, buttons ...gtk.Widgetter) gtk.Widgetter {
	s := adw.NewStatusPage()
	s.SetIconName(icon)
	s.SetTitle(title)
	s.SetDescription(text)
	box := gtk.NewBox(gtk.OrientationVertical, 12)
	box.SetHAlign(gtk.AlignCenter)
	for _, b := range buttons {
		box.Append(b)
	}
	s.SetChild(box)
	return s
}

func (w *Window) welcome() gtk.Widgetter {
	return empty("local.pies.Faktury", "Fakturozaur", "Dodaj firmę, która będzie wystawiać faktury. Na firmie testowej sprawdzisz wszystko bez skutków prawnych.",
		button("Dodaj firmę", func() { w.editCompany(nil) }, "pill", "suggested-action"),
		button("Wypróbuj na firmie testowej", w.addTest, "pill"))
}

func (w *Window) addTest() {
	var c *invoice.Company
	w.busy("Łączę ze środowiskiem testowym KSeF…", func() (err error) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		return w.Office.Record("Dodano firmę testową", func() error {
			c, err = w.Office.AddTestCompany(ctx)
			return err
		})
	}, func(err error) {
		if !w.fail("Nie udało się dodać firmy testowej", err) {
			w.remember(c)
			w.toastUndo("Firma testowa jest gotowa do wysyłania faktur", w.undo)
			w.showUndo()
		}
	})
}

func boxed(rows ...gtk.Widgetter) *gtk.ListBox {
	l := gtk.NewListBox()
	l.SetSelectionMode(gtk.SelectionNone)
	l.AddCSSClass("boxed-list")
	for _, r := range rows {
		l.Append(r)
	}
	return l
}

// archiveButton moves a thing to the archive below its list.
func (w *Window) archiveButton(kind string, id int64, name string) *gtk.Button {
	return iconButton(icon("archive", "package-x-generic-symbolic"), "Przenieś do archiwum", func() {
		w.fail("Nie udało się zarchiwizować", w.do("Zarchiwizowano: "+name, func() error { return w.Office.Hide(kind, id, true) }))
		w.reload()
	})
}

func (w *Window) restoreButton(kind string, id int64, name string) *gtk.Button {
	return iconButton(icon("unarchive", "edit-undo-symbolic"), "Przywróć z archiwum", func() {
		w.fail("Nie udało się przywrócić", w.do("Przywrócono: "+name, func() error { return w.Office.Restore(kind, id) }))
		w.reload()
	})
}

// shelf is a page with the active things and the fold with the archive under them.
type shelf struct {
	box    *gtk.Box
	active *gtk.ListBox
	fold   *gtk.ListBox
	inside *adw.ExpanderRow
	w      *Window
	kind   string
	hidden []func() gtk.Widgetter // made when the fold opens
	shown  int
}

func (w *Window) shelf(kind string) *shelf {
	s := &shelf{w: w, kind: kind, box: gtk.NewBox(gtk.OrientationVertical, 24), active: boxed(), fold: boxed()}
	s.box.Append(s.active)
	s.box.Append(s.fold)
	return s
}

func (s *shelf) clear() {
	s.active.RemoveAll()
	s.fold.RemoveAll()
	s.hidden, s.shown = nil, 0
}

// add puts a thing where it belongs. Make gets the button that moves it.
func (s *shelf) add(id int64, name string, hidden bool, make func(move *gtk.Button) gtk.Widgetter) {
	if hidden {
		s.hidden = append(s.hidden, func() gtk.Widgetter { return make(s.w.restoreButton(s.kind, id, name)) })
		return
	}
	s.active.Append(make(s.w.archiveButton(s.kind, id, name)))
	s.shown++
}

// done shows the fold, and a text if there is nothing active.
func (s *shelf) done(nothing string) {
	if s.shown == 0 {
		s.active.Append(row(nothing, ""))
	}
	s.fold.SetVisible(len(s.hidden) > 0)
	if len(s.hidden) == 0 {
		return
	}
	s.inside = adw.NewExpanderRow()
	s.inside.SetTitle(fmt.Sprintf("Archiwum (%d)", len(s.hidden)))
	s.inside.AddCSSClass("archive")
	fill := func() {
		for _, f := range s.hidden {
			s.inside.AddRow(f())
		}
		s.hidden = nil
	}
	if s.w.unfolded[s.kind] {
		fill()
		s.inside.SetExpanded(true)
	}
	s.inside.NotifyProperty("expanded", func() {
		s.w.unfolded[s.kind] = s.inside.Expanded()
		fill()
	})
	s.fold.Append(s.inside)
}

func title(inv *invoice.Invoice) string {
	switch {
	case inv.Number != "":
		return inv.Number
	case inv.Corrected != nil:
		return "Szkic korekty do " + inv.Corrected.Number
	}
	return "Szkic"
}

// statusText is an invoice's state in a few words, and the style of the label that shows it.
func statusText(inv *invoice.Invoice) (string, string) {
	switch {
	case inv.Status == invoice.Imported && inv.Delivery.KSeFNumber == "":
		return "", ""
	case inv.Status == invoice.Sending:
		return "Sprawdź wysyłkę", "warning"
	case inv.Status == invoice.Draft && inv.Delivery.Error != "":
		return "Niewysłana", "error"
	case inv.Status == invoice.Draft:
		return "Szkic", "dim-label"
	}
	return "W KSeF", "success"
}

// statusLabel shows an invoice's state; one in KSeF has the KSeF icon.
func statusLabel(inv *invoice.Invoice) gtk.Widgetter {
	t, class := statusText(inv)
	if t == "W KSeF" {
		i := gtk.NewImageFromIconName(icon("ksef", "emblem-ok-symbolic"))
		i.SetHAlign(gtk.AlignStart)
		i.AddCSSClass("ksef")
		i.AddCSSClass("connected")
		i.SetTooltipText("W KSeF: " + inv.Delivery.KSeFNumber)
		return i
	}
	l := text(t)
	if class != "" {
		l.AddCSSClass(class)
	}
	return l
}

// invoiceSummary tells about this month's invoices and the drafts.
func invoiceSummary(all []*invoice.Invoice, now time.Time) string {
	month, issued, drafts := now.Format("2006-01"), 0, 0
	for _, inv := range all {
		switch {
		case inv.Hidden:
		case inv.Status == invoice.Draft:
			drafts++
		case strings.HasPrefix(inv.IssueDate, month):
			issued++
		}
	}
	text := "W " + monthsIn[now.Month()-1] + " " + plural(issued, "wystawiona faktura", "wystawione faktury", "wystawionych faktur")
	if issued == 0 {
		text = "W " + monthsIn[now.Month()-1] + " nie ma jeszcze wystawionych faktur"
	}
	if drafts > 0 {
		text += " · " + plural(drafts, "szkic czeka", "szkice czekają", "szkiców czeka") + " na wysłanie"
	}
	return text
}

// monthsIn are the months after "w": "w grudniu".
var monthsIn = []string{"styczniu", "lutym", "marcu", "kwietniu", "maju", "czerwcu", "lipcu", "sierpniu", "wrześniu", "październiku", "listopadzie", "grudniu"}

// top is the line above a list: what it has or a hint, and the button that adds to it.
func top(text, add string, f func(), more ...*gtk.Button) gtk.Widgetter {
	return topWith(topLabel(text), add, f, more...)
}

// topLabel is the text of a top line, to change later.
func topLabel(text string) *gtk.Label {
	l := gtk.NewLabel(text)
	l.SetWrap(true)
	l.SetXAlign(0)
	l.SetHExpand(true)
	l.AddCSSClass("dim-label")
	return l
}

func topWith(l *gtk.Label, add string, f func(), more ...*gtk.Button) gtk.Widgetter {
	box := gtk.NewBox(gtk.OrientationHorizontal, 12)
	box.Append(l)
	if add != "" {
		more = append(more, button(add, f, "suggested-action"))
	}
	for _, b := range more {
		b.SetVAlign(gtk.AlignCenter)
		box.Append(b)
	}
	return box
}

func day(iso string) string {
	if d, err := time.Parse(time.DateOnly, iso); err == nil {
		return d.Format("2.01.2006")
	}
	return iso
}

// open shows an invoice: a draft in the editor, others to read.
func (w *Window) open(id int64) {
	inv, err := w.Office.Invoice(id)
	if w.fail("Nie udało się otworzyć faktury", err) {
		return
	}
	if inv.Status == invoice.Draft {
		w.edit(inv, nil)
	} else {
		w.show(inv)
	}
}

func clientInfo(c *invoice.Client) string {
	var parts []string
	for _, s := range []string{c.TaxID, c.Address1, c.Address2} {
		if s != "" {
			parts = append(parts, s)
		}
	}
	if c.IDKind == invoice.IDEU {
		parts[0] = c.EUPrefix() + parts[0]
	}
	return strings.Join(parts, ", ")
}

// productCount is "1 produkt", "3 produkty" or "5 produktów".
func productCount(n int) string {
	return plural(n, "produkt", "produkty", "produktów")
}

// ksefBadge shows the state of a company's access to KSeF: green if it works (orange for the
// test KSeF), red if KSeF refused the last login, grey if there is none.
func (w *Window) ksefBadge(c *invoice.Company) *gtk.Image {
	state, why := w.Office.KSeFState(c)
	l := gtk.NewImageFromIconName(icon("ksef", "network-server-symbolic"))
	l.SetVAlign(gtk.AlignCenter)
	l.AddCSSClass("ksef")
	where := "KSeF"
	if c.Env == invoice.Test {
		where = "testowego KSeF"
		l.AddCSSClass("test")
	}
	switch state {
	case office.Connected:
		l.AddCSSClass("connected")
		l.SetTooltipText("Dostęp do " + where + " działa")
	case office.Refused:
		l.SetFromIconName(icon("ksef-refused", "network-error-symbolic"))
		l.AddCSSClass("refused")
		l.SetTooltipText(where + " nie przyjął logowania: " + why)
	default:
		l.SetTooltipText("Firma nie ma jeszcze dostępu do " + where)
	}
	return l
}

// tag is a short note beside a row's title, such as whom a product is for.
func tag(text string) *gtk.Label {
	l := gtk.NewLabel(text)
	l.SetEllipsize(pango.EllipsizeEnd)
	l.SetMaxWidthChars(28)
	l.SetTooltipText(text)
	l.SetVAlign(gtk.AlignCenter)
	l.AddCSSClass("tag")
	return l
}

func productInfo(p *invoice.Product) string {
	return invoice.PolishNumber(p.Price) + " netto / " + p.Unit + ", VAT " + invoice.FindRate(p.Rate).Label
}

func (w *Window) companyList() gtk.Widgetter {
	list := w.shelf(store.Companies)
	active := 0
	for _, c := range w.companies {
		if !c.Hidden {
			active++
		}
	}
	for _, c := range w.companies {
		info := "NIP " + c.NIP
		if c.Env == invoice.Test {
			info += " · testowa"
		}
		list.add(c.ID, c.Name, c.Hidden, func(move *gtk.Button) gtk.Widgetter {
			r := row(c.Name, info)
			if !c.Hidden && active > 1 {
				w.draggable(r, c.ID)
			}
			if w.company != nil && c.ID == w.company.ID {
				mark := gtk.NewImageFromIconName("object-select-symbolic")
				mark.SetTooltipText("Ta firma wystawia faktury")
				mark.AddCSSClass("accent")
				r.AddPrefix(mark)
			} else if !c.Hidden {
				r.SetActivatable(true)
				r.SetTooltipText("Kliknij, żeby wystawiać faktury jako ta firma")
				r.ConnectActivated(func() { w.choose(c) })
				r.AddPrefix(gtk.NewImageFromIconName("")) // in line with the mark
			}
			r.AddSuffix(w.ksefBadge(c))
			edit := iconButton("document-edit-symbolic", "Zmień dane firmy", func() { w.editCompany(c) })
			edit.SetVAlign(gtk.AlignCenter)
			edit.AddCSSClass("flat")
			r.AddSuffix(edit)
			r.AddSuffix(move)
			return r
		})
	}
	list.done("Wszystkie firmy są w archiwum")
	list.active.AddCSSClass("big")
	text := "Faktury, szablony i dostęp do KSeF ma każda firma osobno. Klientów i produkty widzą wszystkie."
	if len(w.companies) > 1 {
		text = "Kliknij firmę, żeby wystawiać faktury jako ona. Faktury, szablony i dostęp do KSeF ma każda osobno, klientów i produkty wspólne."
	}
	return column(wide, top(text, "Nowa firma", func() { w.editCompany(nil) }, button("Nowa firma testowa", w.addTest)), list.box)
}
