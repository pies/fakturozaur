package ui

import (
	"context"
	"fmt"
	"html"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/cairo"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"
	"github.com/diamondburned/gotk4/pkg/pangocairo"

	"faktury/internal/invoice"
	"faktury/internal/prices"
	"faktury/internal/stats"
)

var monthNames = []string{"styczeń", "luty", "marzec", "kwiecień", "maj", "czerwiec", "lipiec", "sierpień", "wrzesień", "październik", "listopad", "grudzień"}
var monthShort = []string{"sty", "lut", "mar", "kwi", "maj", "cze", "lip", "sie", "wrz", "paź", "lis", "gru"}

var periodKinds = []struct{ kind, label string }{{stats.Months12, "12 miesięcy"}, {stats.Year, "Rok"}, {stats.AllYears, "Wszystkie lata"}}

var placeNames = map[string]string{"PL": "w Polsce", "EA": "w strefie euro", "CH": "w Szwajcarii", "CZ": "w Czechach", "DK": "w Danii", "SE": "w Szwecji", "NO": "w Norwegii"}

// statistics is the page with the sums and trends of the company's invoices, all in one
// currency. The rates come from NBP, so the numbers come a moment after the page.
func (w *Window) statistics() gtk.Widgetter {
	currency, err := w.Office.Setting("stats-currency")
	w.fail("Nie udało się odczytać ustawień", err)
	if !slices.Contains(currencies, currency) {
		currency = "PLN"
	}
	inflation, err := w.Office.Setting("stats-inflation")
	w.fail("Nie udało się odczytać ustawień", err)
	if w.statsKind == "" {
		w.statsKind, w.statsEnd = stats.Months12, w.Office.Now()
	}
	page := gtk.NewBox(gtk.OrientationVertical, 24)
	body := adw.NewBin()
	head := group("")
	back := iconButton("go-previous-symbolic", "Wcześniej", nil)
	next := iconButton("go-next-symbolic", "Później", nil)
	w.statsArrows = [2]*gtk.Button{back, next}
	var labels []string
	for _, k := range periodKinds {
		labels = append(labels, k.label)
	}
	kinds := gtk.NewDropDownFromStrings(labels)
	kinds.SetTooltipText("Okres")
	kinds.SetSelected(uint(slices.IndexFunc(periodKinds, func(k struct{ kind, label string }) bool { return k.kind == w.statsKind })))
	money := gtk.NewDropDownFromStrings(currencies)
	money.SetTooltipText("Waluta, na którą przeliczyć kwoty")
	money.SetSelected(uint(slices.Index(currencies, currency)))
	real := gtk.NewCheckButtonWithLabel("Po inflacji")
	real.SetActive(inflation == "on")
	controls := gtk.NewBox(gtk.OrientationHorizontal, 6)
	controls.SetVAlign(gtk.AlignCenter)
	for _, c := range []gtk.Widgetter{back, next, kinds, money, real} {
		controls.Append(c)
	}
	head.SetHeaderSuffix(controls)
	page.Append(head)
	page.Append(body)

	var entries []stats.Entry
	var index map[string]float64 // of prices, for the inflation
	var first, last time.Time
	show := func() {
		if entries == nil {
			return
		}
		p := stats.Pick(w.statsKind, w.statsEnd, entries, w.Office.Now())
		head.SetTitle(p.Label)
		head.SetDescription("")
		shown := entries
		if real.Active() && index != nil {
			var base string
			shown, base = stats.Deflate(entries, index)
			head.SetDescription(fmt.Sprintf("Kwoty w cenach z %s, według inflacji %s (Eurostat).", ofMonth(base), placeNames[prices.Places[currency]]))
		}
		month := time.Date(w.statsEnd.Year(), w.statsEnd.Month(), 1, 0, 0, 0, 0, time.UTC)
		year := w.statsKind == stats.Year
		back.SetVisible(w.statsKind != stats.AllYears)
		next.SetVisible(w.statsKind != stats.AllYears)
		back.SetSensitive(month.After(first) && (!year || month.Year() > first.Year()))
		next.SetSensitive(month.Before(last) && (!year || month.Year() < last.Year()))
		body.SetChild(w.statsBody(shown, p, currency))
	}
	move := func(n int) { // by 12 months, or by a year
		end := w.statsEnd.AddDate(0, 12*n, 0)
		if end.After(last) {
			end = last
		}
		if end.Before(first) {
			end = first
		}
		w.statsEnd = end
		show()
	}
	back.ConnectClicked(func() { move(-1) })
	next.ConnectClicked(func() { move(1) })
	var load func()
	load = func() {
		spin := adw.NewSpinner()
		spin.SetSizeRequest(32, 32)
		spin.SetMarginTop(48)
		body.SetChild(spin)
		money.SetSensitive(false)
		_, known := prices.Places[currency]
		real.SetSensitive(known)
		real.SetTooltipText("")
		if !known {
			real.SetTooltipText("Eurostat nie ma aktualnych danych o inflacji dla " + currency)
		}
		company, want, deflate := w.company.ID, currency, real.Active() && known
		go func() {
			got, err := w.Office.Statistics(context.Background(), company, want)
			var idx map[string]float64
			if err == nil && deflate {
				idx, err = w.Office.Prices(context.Background(), want)
			}
			glib.IdleAdd(func() {
				if want != currency || deflate != (real.Active() && real.Sensitive()) { // changed meanwhile
					return
				}
				money.SetSensitive(true)
				if err != nil {
					s := adw.NewStatusPage()
					s.SetIconName("network-error-symbolic")
					s.SetTitle("Nie udało się przeliczyć kwot")
					s.SetDescription(html.EscapeString(textOf(err)))
					s.SetChild(button("Spróbuj jeszcze raz", load, "pill"))
					body.SetChild(s)
					return
				}
				entries, index = got, idx
				if len(entries) == 0 {
					body.SetChild(empty("x-office-document-symbolic", "Nie ma jeszcze czego liczyć", "Statystyki pojawią się po wysłaniu pierwszej faktury."))
					return
				}
				first, last = stats.Bounds(entries, w.Office.Now())
				move(0) // within the bounds
			})
		}()
	}
	kinds.NotifyProperty("selected", func() {
		i := int(kinds.Selected())
		if i < 0 || i >= len(periodKinds) {
			return
		}
		w.statsKind = periodKinds[i].kind
		if w.statsKind == stats.Months12 { // the last 12 months, and from there back
			w.statsEnd = last
		}
		show()
	})
	money.NotifyProperty("selected", func() {
		i := int(money.Selected())
		if i < 0 || i >= len(currencies) || currencies[i] == currency {
			return
		}
		currency = currencies[i]
		w.fail("Nie udało się zapisać ustawień", w.Office.SaveSetting("stats-currency", currency))
		load()
	})
	real.ConnectToggled(func() {
		value := ""
		if real.Active() {
			value = "on"
		}
		w.fail("Nie udało się zapisać ustawień", w.Office.SaveSetting("stats-inflation", value))
		load()
	})
	load()
	return column(wide, page)
}

// statsBody shows one period.
func (w *Window) statsBody(entries []stats.Entry, p stats.Period, currency string) gtk.Widgetter {
	box := gtk.NewBox(gtk.OrientationVertical, 24)
	now := stats.Sum(entries, p)
	before := stats.Sum(entries, p.Before())
	compare := p.Kind != stats.AllYears && before.Invoices+before.Corrections > 0
	versus := "rok wcześniej"
	if p.Kind == stats.Months12 {
		versus = "12 miesięcy wcześniej"
	}

	tiles := gtk.NewFlowBox()
	tiles.SetSelectionMode(gtk.SelectionNone)
	tiles.SetHomogeneous(true)
	tiles.SetMinChildrenPerLine(2)
	tiles.SetMaxChildrenPerLine(3)
	tiles.SetRowSpacing(12)
	tiles.SetColumnSpacing(12)
	tile := func(title, value string, change string) {
		b := gtk.NewBox(gtk.OrientationVertical, 4)
		b.AddCSSClass("card")
		b.AddCSSClass("stat")
		t := gtk.NewLabel(title)
		t.SetXAlign(0)
		t.AddCSSClass("dim-label")
		t.AddCSSClass("caption-heading")
		v := gtk.NewLabel(value)
		v.SetXAlign(0)
		v.AddCSSClass("title-2")
		v.AddCSSClass("numeric")
		v.SetEllipsize(pango.EllipsizeEnd)
		v.SetTooltipText(value)
		b.Append(t)
		b.Append(v)
		c := gtk.NewLabel(change)
		c.SetXAlign(0)
		c.AddCSSClass("dim-label")
		c.AddCSSClass("caption")
		c.SetWrap(true)
		c.SetVisible(change != "")
		b.Append(c)
		tiles.Append(b)
	}
	change := func(a, b float64) string {
		if !compare {
			return ""
		}
		if b == 0 {
			return "wcześniej nic · " + versus
		}
		d := (a - b) / math.Abs(b) * 100
		arrow := "▲"
		if d < 0 {
			arrow = "▼"
		}
		if math.Abs(d) < 0.5 {
			return "bez zmian · " + versus
		}
		return fmt.Sprintf("%s %s%% · %s", arrow, invoice.PolishNumber(fmt.Sprintf("%.0f", math.Abs(d))), versus)
	}
	tile("Przychód netto", amount(now.Net, currency), change(now.Net, before.Net))
	tile("Brutto", amount(now.Gross, currency), change(now.Gross, before.Gross))
	tile("VAT", amount(now.VAT, currency), change(now.VAT, before.VAT))
	count := fmt.Sprint(now.Invoices)
	if now.Corrections > 0 {
		count += fmt.Sprintf(" + %d kor.", now.Corrections)
	}
	tile("Faktury", count, change(float64(now.Invoices), float64(before.Invoices)))
	avg, prevAvg := 0.0, 0.0
	if now.Invoices > 0 {
		avg = now.Net / float64(now.Invoices)
	}
	if before.Invoices > 0 {
		prevAvg = before.Net / float64(before.Invoices)
	}
	tile("Średnio na fakturę", amount(avg, currency), change(avg, prevAvg))
	tile("Klienci", fmt.Sprint(now.Clients), change(float64(now.Clients), float64(before.Clients)))
	box.Append(tiles)

	bars := stats.Bars(entries, p)
	chartGroup := group("Netto w miesiącach")
	if len(bars) > 0 && len(bars[0].Key) == 4 {
		chartGroup.SetTitle("Netto w latach")
	}
	if len(bars) > 0 && len(bars[0].Key) == 7 {
		chartGroup.Add(yearsChart(stats.Years(entries, p, w.Office.Now()), p.Months(), currency))
	} else {
		chartGroup.Add(chart(bars, currency))
	}
	box.Append(chartGroup)

	shares := func(title string, parts []stats.Share, total float64, unit func(int) string, pie bool) {
		if len(parts) == 0 {
			return
		}
		g := group(title)
		list := boxed()
		hasRest := pie && len(parts) == 6
		for i, s := range parts {
			share := 0.0
			if total != 0 {
				share = s.Net / total
			}
			r := row(s.Name, fmt.Sprintf("%s · %s%%", unit(s.Count), invoice.PolishNumber(fmt.Sprintf("%.1f", share*100))))
			if pie {
				r.AddPrefix(swatch(i, hasRest && i == len(parts)-1))
			} else {
				bar := gtk.NewLevelBar()
				bar.SetValue(math.Max(0, math.Min(1, share)))
				bar.SetSizeRequest(90, -1)
				bar.SetVAlign(gtk.AlignCenter)
				r.AddSuffix(bar)
			}
			v := gtk.NewLabel(amount(s.Net, currency))
			v.AddCSSClass("numeric")
			v.SetSizeRequest(130, -1)
			v.SetXAlign(1)
			r.AddSuffix(v)
			list.Append(r)
		}
		if pie { // the circle beside the list, or above it in a narrow window
			both := gtk.NewBox(gtk.OrientationHorizontal, 24)
			if w.narrow {
				both.SetOrientation(gtk.OrientationVertical)
			}
			list.SetHExpand(true)
			list.SetVAlign(gtk.AlignCenter)
			both.Append(donut(parts, hasRest, currency))
			both.Append(list)
			g.Add(both)
		} else {
			g.Add(list)
		}
		box.Append(g)
	}
	invoices := func(n int) string { return plural(n, "faktura", "faktury", "faktur") }
	shares("Najwięksi klienci", stats.Clients(entries, p, 8), now.Net, invoices, false)
	productNet := 0.0
	products := stats.Products(entries, p, 6) // five colours and the rest
	for _, s := range products {
		productNet += s.Net
	}
	shares("Co się sprzedaje", products, productNet, func(n int) string { return plural(n, "pozycja", "pozycje", "pozycji") }, true)
	if c := stats.Currencies(entries, p); len(c) > 1 || len(c) == 1 && c[0].Name != currency {
		shares("Waluty faktur", c, now.Net, invoices, false)
	}

	table := group("")
	months := adw.NewExpanderRow()
	months.SetTitle("Tabela")
	months.SetSubtitle("Netto i liczba faktur")
	for i := len(bars) - 1; i >= 0; i-- {
		b := bars[i]
		r := row(barName(b.Key), invoices(b.Count))
		v := gtk.NewLabel(amount(b.Net, currency))
		v.AddCSSClass("numeric")
		r.AddSuffix(v)
		months.AddRow(r)
	}
	table.Add(months)
	box.Append(table)
	return box
}

func plural(n int, one, few, many string) string {
	word := many
	switch {
	case n == 1:
		word = one
	case n%10 >= 2 && n%10 <= 4 && (n%100 < 12 || n%100 > 14):
		word = few
	}
	return fmt.Sprintf("%d %s", n, word)
}

// amount is a sum to read, in whole units: "12 346 EUR".
func amount(v float64, currency string) string {
	return strings.TrimSuffix(invoice.Amount(math.Round(v)*100).Polish(), ",00") + " " + currency
}

// compact is a sum for a glance: "8 450 PLN", "33,1 tys. PLN", "1,25 mln PLN".
func compact(v float64, currency string) string {
	trim := func(s string) string {
		return strings.TrimSuffix(strings.TrimSuffix(strings.TrimRight(s, "0"), ","), ".")
	}
	switch a := math.Abs(v); {
	case a >= 1e6:
		return trim(invoice.PolishNumber(fmt.Sprintf("%.2f", v/1e6))) + " mln " + currency
	case a >= 1e4:
		return trim(invoice.PolishNumber(fmt.Sprintf("%.1f", v/1e3))) + " tys. " + currency
	}
	return amount(v, currency)
}

// short is a sum for an axis: "12 tys.", "1,5 mln".
func short(v float64) string {
	a := math.Abs(v)
	switch {
	case a >= 1e6:
		return invoice.PolishNumber(strings.TrimSuffix(strings.TrimSuffix(fmt.Sprintf("%.1f", v/1e6), "0"), ".")) + " mln"
	case a >= 1e3:
		return invoice.PolishNumber(fmt.Sprintf("%.0f", v/1e3)) + " tys."
	}
	return invoice.PolishNumber(fmt.Sprintf("%.0f", v))
}

var monthsOf = []string{"stycznia", "lutego", "marca", "kwietnia", "maja", "czerwca", "lipca", "sierpnia", "września", "października", "listopada", "grudnia"}

// ofMonth is "z grudnia 2025" without the "z": a month in the genitive.
func ofMonth(key string) string {
	var m int
	if len(key) == 7 {
		fmt.Sscanf(key[5:], "%d", &m)
	}
	if m < 1 || m > 12 {
		return key
	}
	return monthsOf[m-1] + " " + key[:4]
}

// barName is "marzec 2026", or a year.
func barName(key string) string {
	if len(key) == 7 {
		var m int
		fmt.Sscanf(key[5:], "%d", &m)
		if m >= 1 && m <= 12 {
			return monthNames[m-1] + " " + key[:4]
		}
	}
	return key
}

// niceStep is a round step for about n lines of the grid up to top.
func niceStep(top float64, n int) float64 {
	if top <= 0 {
		return 1
	}
	raw := top / float64(n)
	p := math.Pow(10, math.Floor(math.Log10(raw)))
	for _, m := range []float64{1, 2, 2.5, 5, 10} {
		if m*p >= raw {
			return m * p
		}
	}
	return 10 * p
}

// drawing has what every chart draws with.
type drawing struct {
	a       *gtk.DrawingArea
	cr      *cairo.Context
	r, g, b float64 // the ink of the text
}

func newDrawing(a *gtk.DrawingArea, cr *cairo.Context) *drawing {
	ink := a.Color()
	return &drawing{a, cr, float64(ink.Red()), float64(ink.Green()), float64(ink.Blue())}
}

// text writes small text: anchored at its right end, its middle or its left end.
func (d *drawing) text(s string, x, y float64, anchor float64, alpha float64, bold bool) (w, h float64) {
	l := d.a.CreatePangoLayout(s)
	attrs := pango.NewAttrList()
	attrs.Insert(pango.NewAttrScale(0.8))
	if bold {
		attrs.Insert(pango.NewAttrWeight(pango.WeightBold))
	}
	l.SetAttributes(attrs)
	pw, ph := l.PixelSize()
	d.cr.SetSourceRGBA(d.r, d.g, d.b, alpha)
	d.cr.MoveTo(x-float64(pw)*anchor, y)
	pangocairo.ShowLayout(d.cr, l)
	return float64(pw), float64(ph)
}

func (d *drawing) size(s string) float64 {
	w, _ := d.a.CreatePangoLayout(s).PixelSize()
	return float64(w) * 0.8
}

// axis draws a quiet grid up to a round top, and gives where a value goes.
func (d *drawing) axis(top float64, left, right, bottom, height float64) (float64, func(float64) float64) {
	step := niceStep(top, 4)
	top = math.Max(step, math.Ceil(top/step)*step)
	y := func(v float64) float64 { return bottom - math.Max(0, v)/top*height }
	d.cr.SetLineWidth(1)
	for v := 0.0; v <= top+step/2; v += step {
		yy := math.Round(y(v)) + 0.5
		alpha := 0.1
		if v == 0 {
			alpha = 0.3
		}
		d.cr.SetSourceRGBA(d.r, d.g, d.b, alpha)
		d.cr.MoveTo(left, yy)
		d.cr.LineTo(right, yy)
		d.cr.Stroke()
		d.text(short(v), left-8, yy-8, 1, 0.6, false)
	}
	return top, y
}

// axisRoom is how far from the left the plot starts, so that the axis labels fit.
func (d *drawing) axisRoom(top float64) float64 {
	step := niceStep(top, 4)
	top = math.Max(step, math.Ceil(top/step)*step)
	widest := 0.0
	for v := 0.0; v <= top+step/2; v += step {
		widest = math.Max(widest, d.size(short(v)))
	}
	return widest + 10
}

func monthLabel(key string, first bool) string {
	var m int
	fmt.Sscanf(key[5:], "%d", &m)
	if m < 1 || m > 12 {
		return key
	}
	label := monthShort[m-1]
	if m == 1 || first {
		label += " " + key[2:4]
	}
	return label
}

func chartCard() (*gtk.Box, *gtk.DrawingArea) {
	box := gtk.NewBox(gtk.OrientationVertical, 8)
	box.AddCSSClass("card")
	box.AddCSSClass("chart")
	area := gtk.NewDrawingArea()
	area.SetHExpand(true)
	box.Append(area)
	return box, area
}

// chart draws a bar for each year.
func chart(bars []stats.Bar, currency string) gtk.Widgetter {
	box, area := chartCard()
	area.SetContentHeight(240)
	hover := -1
	var slot, left float64
	at := func(x float64) int {
		i := int((x - left) / slot)
		if slot <= 0 || x < left || i >= len(bars) {
			return -1
		}
		return i
	}
	area.SetDrawFunc(func(a *gtk.DrawingArea, cr *cairo.Context, width, height int) {
		d := newDrawing(a, cr)
		accent := adw.StyleManagerGetDefault().AccentColorRGBA()
		top := 0.0
		for _, x := range bars {
			top = math.Max(top, x.Net)
		}
		left = d.axisRoom(top)
		bottom := float64(height) - 22
		_, y := d.axis(top, left, float64(width), bottom, bottom-8)
		slot = (float64(width) - left) / float64(len(bars))
		barWidth := math.Max(2, math.Min(slot*0.62, 48))
		for i, x := range bars {
			cx := left + slot*(float64(i)+0.5)
			alpha := 1.0
			if hover >= 0 && hover != i {
				alpha = 0.55
			}
			if x.Net > 0 {
				h := bottom - y(x.Net)
				rad := math.Min(4, math.Min(barWidth/2, h))
				x0, x1, y0 := cx-barWidth/2, cx+barWidth/2, y(x.Net)
				cr.NewPath()
				cr.MoveTo(x0, bottom)
				cr.LineTo(x0, y0+rad)
				cr.Arc(x0+rad, y0+rad, rad, math.Pi, 1.5*math.Pi)
				cr.Arc(x1-rad, y0+rad, rad, 1.5*math.Pi, 2*math.Pi)
				cr.LineTo(x1, bottom)
				cr.ClosePath()
				cr.SetSourceRGBA(float64(accent.Red()), float64(accent.Green()), float64(accent.Blue()), alpha)
				cr.Fill()
			}
			label := x.Key
			if len(x.Key) == 7 {
				label = monthLabel(x.Key, i == 0)
			}
			if i%int(math.Ceil(34/slot)) == 0 || i == hover {
				d.text(label, cx, bottom+4, 0.5, 0.6, false)
			}
		}
	})
	t := newTip(area)
	motion := gtk.NewEventControllerMotion()
	motion.ConnectMotion(func(x, y float64) {
		i := at(x)
		if i != hover {
			hover = i
			area.QueueDraw()
		}
		if i < 0 {
			t.hide()
			return
		}
		b := bars[i]
		rows := []tipRow{{name: "Netto", value: compact(b.Net, currency), bold: true},
			{name: "Faktury", value: fmt.Sprint(b.Count)}}
		if b.Count > 0 {
			rows = append(rows, tipRow{name: "Średnio na fakturę", value: compact(b.Net/float64(b.Count), currency)})
		}
		if i > 0 {
			rows = append(rows, tipRow{name: "Wobec " + bars[i-1].Key, value: change(b.Net, bars[i-1].Net)})
		}
		t.show(i, x, y, barName(b.Key), rows, nil)
	})
	motion.ConnectLeave(func() { hover = -1; area.QueueDraw(); t.hide() })
	area.AddController(motion)
	return box
}

// yearsChart draws the months of the period as a line, over the same months of every
// other year: thin, and fainter the older they are.
func yearsChart(series []stats.Series, months []string, currency string) gtk.Widgetter {
	box, area := chartCard()
	area.SetContentHeight(280)
	hover := -1
	var slot, left float64
	at := func(x float64) int {
		i := int(math.Round((x - left) / slot))
		if slot <= 0 || x < left-slot/2 || i < 0 || i >= len(months) {
			return -1
		}
		return i
	}
	others := 0
	newest := 0
	for _, s := range series {
		if !s.Current {
			others++
			newest = max(newest, s.Year)
		}
	}
	oldest := newest - others + 1
	shade := func(s stats.Series) float64 { // 0.2 for the oldest, 0.7 for the newest
		if others <= 1 {
			return 0.6
		}
		return 0.2 + 0.5*math.Max(0, float64(s.Year-oldest))/float64(max(1, newest-oldest))
	}
	area.SetDrawFunc(func(a *gtk.DrawingArea, cr *cairo.Context, width, height int) {
		d := newDrawing(a, cr)
		accent := adw.StyleManagerGetDefault().AccentColorRGBA()
		top := 0.0
		labelRoom := 0.0
		for _, s := range series {
			for i, v := range s.Net {
				if s.Known[i] {
					top = math.Max(top, v)
				}
			}
			labelRoom = math.Max(labelRoom, d.size(s.Label))
		}
		left = d.axisRoom(top)
		right := float64(width) - labelRoom - 10
		bottom := float64(height) - 22
		_, y := d.axis(top, left, right, bottom, bottom-10)
		slot = (right - left - 12) / float64(max(1, len(months)-1))
		x := func(i int) float64 { return left + 6 + slot*float64(i) }
		if hover >= 0 {
			cr.SetSourceRGBA(d.r, d.g, d.b, 0.25)
			cr.SetLineWidth(1)
			cr.MoveTo(math.Round(x(hover))+0.5, bottom)
			cr.LineTo(math.Round(x(hover))+0.5, 4)
			cr.Stroke()
		}
		line := func(s stats.Series) (lastX, lastY float64, ok bool) {
			cr.NewPath()
			started := false
			for i, v := range s.Net {
				if !s.Known[i] {
					started = false
					continue
				}
				if started {
					cr.LineTo(x(i), y(v))
				} else {
					cr.MoveTo(x(i), y(v))
					started = true
				}
				lastX, lastY, ok = x(i), y(v), true
			}
			cr.Stroke()
			return
		}
		type label struct {
			text     string
			y, alpha float64
			bold     bool
			x        float64
		}
		var labels []label
		var current *stats.Series
		for _, s := range series {
			if s.Current {
				current = &s
				continue
			}
			cr.SetLineWidth(1.5)
			cr.SetSourceRGBA(d.r, d.g, d.b, shade(s))
			if lx, ly, ok := line(s); ok {
				labels = append(labels, label{s.Label, ly, math.Min(1, shade(s)+0.2), false, lx + 6})
			}
		}
		if current != nil {
			ar, ag, ab := float64(accent.Red()), float64(accent.Green()), float64(accent.Blue())
			cr.SetLineWidth(2.5)
			cr.SetSourceRGBA(ar, ag, ab, 1)
			if lx, ly, ok := line(*current); ok {
				labels = append(labels, label{current.Label, ly, 1, true, lx + 8})
			}
			for i, v := range current.Net { // points, with a ring the colour of the card
				if !current.Known[i] {
					continue
				}
				cr.NewPath()
				cr.Arc(x(i), y(v), 5.5, 0, 2*math.Pi)
				if adw.StyleManagerGetDefault().Dark() {
					cr.SetSourceRGBA(0.21, 0.21, 0.23, 1)
				} else {
					cr.SetSourceRGBA(1, 1, 1, 1)
				}
				cr.Fill()
				cr.NewPath()
				cr.Arc(x(i), y(v), 4, 0, 2*math.Pi)
				cr.SetSourceRGBA(ar, ag, ab, 1)
				cr.Fill()
			}
		}
		// names at the ends of the lines: the chosen year first, then the newest, none on another
		slices.SortStableFunc(labels, func(p, q label) int {
			if p.bold != q.bold {
				if p.bold {
					return -1
				}
				return 1
			}
			return strings.Compare(q.text, p.text)
		})
		var taken []float64
		for _, l := range labels {
			if slices.ContainsFunc(taken, func(t float64) bool { return math.Abs(t-l.y) < 12 }) {
				continue
			}
			taken = append(taken, l.y)
			d.text(l.text, l.x, l.y-8, 0, l.alpha, l.bold)
		}
		every := int(math.Ceil(34 / slot))
		for i, m := range months {
			if i%every == 0 || i == hover {
				d.text(monthLabel(m, i == 0), x(i), bottom+4, 0.5, 0.6, false)
			}
		}
	})
	t := newTip(area)
	motion := gtk.NewEventControllerMotion()
	moved := func(x, y float64) {
		i := at(x)
		if i != hover {
			hover = i
			area.QueueDraw()
		}
		if i < 0 {
			t.hide()
			return
		}
		var m int
		fmt.Sscanf(months[i][5:], "%d", &m)
		ink := area.Color()
		accent := adw.StyleManagerGetDefault().AccentColorRGBA()
		var rows []tipRow
		for j := len(series) - 1; j >= 0; j-- { // the newest first
			s := series[j]
			if !s.Known[i] {
				continue
			}
			r := tipRow{name: s.Label, value: compact(s.Net[i], currency), note: plural(s.Count[i], "faktura", "faktury", "faktur"), bold: s.Current,
				dot: [4]float64{float64(ink.Red()), float64(ink.Green()), float64(ink.Blue()), shade(s)}}
			if s.Current {
				r.dot = [4]float64{float64(accent.Red()), float64(accent.Green()), float64(accent.Blue()), 1}
			}
			if j > 0 && series[j-1].Known[i] && series[j-1].Year == s.Year-1 {
				r.change = change(s.Net[i], series[j-1].Net[i])
			}
			rows = append(rows, r)
		}
		if len(rows) == 0 {
			t.hide()
			return
		}
		var spark []sparkBar // this month over the years, the oldest first
		for _, s := range series {
			if s.Known[i] {
				spark = append(spark, sparkBar{s.Label, s.Net[i], s.Current})
			}
		}
		t.show(i, x, y, strings.ToUpper(monthNames[m-1][:1])+monthNames[m-1][1:], rows, spark)
	}
	motion.ConnectMotion(moved)
	hoverForTests = moved
	motion.ConnectLeave(func() { hover = -1; area.QueueDraw(); t.hide() })
	area.AddController(motion)
	return box
}

// sliceColors are the categorical colours, light and dark, in a fixed order.
var sliceColors = [][2]string{{"#257de0", "#338ced"}, {"#f47230", "#e76624"}, {"#00b894", "#00a888"}, {"#f2a600", "#d28e05"}, {"#ee7fac", "#e24d8b"}}

func sliceColor(i int, dark bool) (r, g, b float64) {
	c := sliceColors[i%len(sliceColors)][0]
	if dark {
		c = sliceColors[i%len(sliceColors)][1]
	}
	var x, y, z int
	fmt.Sscanf(c, "#%02x%02x%02x", &x, &y, &z)
	return float64(x) / 255, float64(y) / 255, float64(z) / 255
}

// swatch is the colour of a slice, beside its name in the list.
func swatch(i int, rest bool) *gtk.DrawingArea {
	a := gtk.NewDrawingArea()
	a.SetContentWidth(12)
	a.SetContentHeight(12)
	a.SetVAlign(gtk.AlignCenter)
	a.SetDrawFunc(func(a *gtk.DrawingArea, cr *cairo.Context, w, h int) {
		r, g, b := sliceColor(i, adw.StyleManagerGetDefault().Dark())
		if rest {
			d := newDrawing(a, cr)
			r, g, b = d.r, d.g, d.b
			cr.SetSourceRGBA(r, g, b, 0.3)
		} else {
			cr.SetSourceRGBA(r, g, b, 1)
		}
		cr.Arc(6, 6, 6, 0, 2*math.Pi)
		cr.Fill()
	})
	return a
}

// donut shows how the parts make up the whole; the last part may be the rest, in grey.
func donut(parts []stats.Share, hasRest bool, currency string) gtk.Widgetter {
	area := gtk.NewDrawingArea()
	area.SetContentWidth(200)
	area.SetContentHeight(200)
	area.SetHAlign(gtk.AlignCenter)
	area.SetVAlign(gtk.AlignCenter)
	total := 0.0
	for _, p := range parts {
		total += math.Max(0, p.Net)
	}
	angle := func(v float64) float64 { return v / total * 2 * math.Pi }
	hover := -1
	at := func(x, y float64) int {
		dx, dy := x-100, y-100
		r := math.Hypot(dx, dy)
		if r < 56 || r > 96 || total <= 0 {
			return -1
		}
		a := math.Atan2(dy, dx) + math.Pi/2
		if a < 0 {
			a += 2 * math.Pi
		}
		sum := 0.0
		for i, p := range parts {
			sum += angle(math.Max(0, p.Net))
			if a <= sum {
				return i
			}
		}
		return -1
	}
	area.SetDrawFunc(func(a *gtk.DrawingArea, cr *cairo.Context, width, height int) {
		d := newDrawing(a, cr)
		dark := adw.StyleManagerGetDefault().Dark()
		start := -math.Pi / 2
		for i, p := range parts {
			sweep := angle(math.Max(0, p.Net))
			if sweep <= 0 {
				continue
			}
			outer := 92.0
			if i == hover {
				outer = 97
			}
			cr.NewPath()
			cr.Arc(100, 100, outer, start, start+sweep)
			cr.ArcNegative(100, 100, 60, start+sweep, start)
			cr.ClosePath()
			if hasRest && i == len(parts)-1 {
				cr.SetSourceRGBA(d.r, d.g, d.b, 0.3)
			} else {
				r, g, b := sliceColor(i, dark)
				cr.SetSourceRGBA(r, g, b, 1)
			}
			cr.Fill()
			// a gap of the card's colour between the slices
			cr.SetLineWidth(2)
			if dark {
				cr.SetSourceRGBA(0.21, 0.21, 0.23, 1)
			} else {
				cr.SetSourceRGBA(1, 1, 1, 1)
			}
			cr.MoveTo(100+58*math.Cos(start), 100+58*math.Sin(start))
			cr.LineTo(100+99*math.Cos(start), 100+99*math.Sin(start))
			cr.Stroke()
			start += sweep
		}
		d.text(short(total), 100, 82, 0.5, 1, true)
		d.text(currency+" netto", 100, 101, 0.5, 0.6, false)
	})
	t := newTip(area)
	motion := gtk.NewEventControllerMotion()
	motion.ConnectMotion(func(x, y float64) {
		i := at(x, y)
		if i != hover {
			hover = i
			area.QueueDraw()
		}
		if i < 0 {
			t.hide()
			return
		}
		p := parts[i]
		r, g, b := sliceColor(i, adw.StyleManagerGetDefault().Dark())
		dot := [4]float64{r, g, b, 1}
		if hasRest && i == len(parts)-1 {
			ink := area.Color()
			dot = [4]float64{float64(ink.Red()), float64(ink.Green()), float64(ink.Blue()), 0.3}
		}
		rows := []tipRow{{name: "Netto", value: compact(p.Net, currency), bold: true, dot: dot},
			{name: "Udział", value: invoice.PolishNumber(fmt.Sprintf("%.1f", p.Net/total*100)) + "%"},
			{name: "Na fakturach", value: plural(p.Count, "raz", "razy", "razy")}}
		if p.Count > 0 {
			rows = append(rows, tipRow{name: "Średnio", value: compact(p.Net/float64(p.Count), currency)})
		}
		t.show(i, x, y, p.Name, rows, nil)
	})
	motion.ConnectLeave(func() { hover = -1; area.QueueDraw(); t.hide() })
	area.AddController(motion)
	return area
}

// hoverForTests moves the pointer over the last line chart.
var hoverForTests func(x, y float64)

// change is "▲ 12%", "▼ 3%" or "bez zmian".
func change(now, before float64) string {
	if before == 0 {
		return ""
	}
	d := (now - before) / math.Abs(before) * 100
	switch {
	case math.Abs(d) < 0.5:
		return "bez zmian"
	case d > 0:
		return "▲ " + invoice.PolishNumber(fmt.Sprintf("%.0f", d)) + "%"
	}
	return "▼ " + invoice.PolishNumber(fmt.Sprintf("%.0f", -d)) + "%"
}

// tipRow is a line of a chart's tip: a dot of the series' colour, its name, the amount, and more.
type tipRow struct {
	dot          [4]float64 // none if transparent
	name, value  string
	note, change string
	bold         bool
}

// tip is what a chart shows at once beside the pointer, instead of a slow tooltip.
type tip struct {
	pop   *gtk.Popover
	grid  *gtk.Grid
	head  *gtk.Label
	spark *gtk.DrawingArea
	bars  []sparkBar
	at    int // what it shows
}

// sparkBar is a year in the small chart of a tip.
type sparkBar struct {
	label   string
	value   float64
	current bool
}

func newTip(area *gtk.DrawingArea) *tip {
	t := &tip{pop: gtk.NewPopover(), grid: gtk.NewGrid(), head: gtk.NewLabel(""), at: -1}
	t.pop.SetAutohide(false)
	t.pop.SetHasArrow(false)
	t.pop.SetCanTarget(false) // the pointer goes on to the chart
	t.pop.SetCanFocus(false)
	t.pop.SetPosition(gtk.PosTop)
	t.pop.AddCSSClass("chart-tip")
	t.head.SetXAlign(0)
	t.head.AddCSSClass("heading")
	t.head.SetMaxWidthChars(40)
	t.head.SetWrap(true)
	t.grid.SetRowSpacing(4)
	t.grid.SetColumnSpacing(10)
	box := gtk.NewBox(gtk.OrientationVertical, 8)
	box.Append(t.head)
	t.spark = gtk.NewDrawingArea()
	t.spark.SetContentHeight(64)
	t.spark.SetContentWidth(240)
	t.spark.SetDrawFunc(t.drawSpark)
	box.Append(t.spark)
	box.Append(t.grid)
	t.pop.SetChild(box)
	t.pop.SetParent(area)
	area.ConnectDestroy(t.pop.Unparent)
	return t
}

func (t *tip) show(at int, x, y float64, title string, rows []tipRow, spark []sparkBar) {
	if at != t.at {
		t.at = at
		t.head.SetText(title)
		t.bars = spark
		t.spark.SetVisible(len(spark) > 1)
		t.spark.QueueDraw()
		for c := t.grid.FirstChild(); c != nil; c = t.grid.FirstChild() {
			t.grid.Remove(c)
		}
		for i, r := range rows {
			if r.dot[3] > 0 {
				dot := r.dot
				d := gtk.NewDrawingArea()
				d.SetContentWidth(10)
				d.SetContentHeight(10)
				d.SetVAlign(gtk.AlignCenter)
				d.SetDrawFunc(func(_ *gtk.DrawingArea, cr *cairo.Context, _, _ int) {
					cr.SetSourceRGBA(dot[0], dot[1], dot[2], dot[3])
					cr.Arc(5, 5, 5, 0, 2*math.Pi)
					cr.Fill()
				})
				t.grid.Attach(d, 0, i, 1, 1)
			}
			cells := []string{r.name, r.value, r.note, r.change}
			for j, text := range cells {
				if text == "" {
					continue
				}
				l := gtk.NewLabel(text)
				l.SetXAlign(map[bool]float32{true: 1, false: 0}[j > 0])
				if j > 0 {
					l.AddCSSClass("numeric")
				}
				if j >= 2 || !r.bold && j == 0 {
					l.AddCSSClass("dim-label")
				}
				if r.bold && j < 2 {
					l.AddCSSClass("heading")
				}
				t.grid.Attach(l, j+1, i, 1, 1)
			}
		}
	}
	rect := gdk.NewRectangle(int(x), int(y)-6, 1, 1)
	t.pop.SetPointingTo(&rect)
	if !t.pop.Visible() {
		t.pop.Popup()
	}
}

// drawSpark draws a bar for each year, the chosen one in the accent colour, and the first
// and the last year under them.
func (t *tip) drawSpark(a *gtk.DrawingArea, cr *cairo.Context, width, height int) {
	if len(t.bars) == 0 {
		return
	}
	d := newDrawing(a, cr)
	accent := adw.StyleManagerGetDefault().AccentColorRGBA()
	top := 0.0
	for _, b := range t.bars {
		top = math.Max(top, b.value)
	}
	if top <= 0 {
		top = 1
	}
	bottom := float64(height) - 16
	slot := float64(width) / float64(len(t.bars))
	bar := math.Max(2, math.Min(slot-2, 18)) // a gap of at least 2px
	for i, b := range t.bars {
		h := math.Max(0, b.value) / top * (bottom - 2)
		x := slot*float64(i) + (slot-bar)/2
		rad := math.Min(2, math.Min(bar/2, h))
		cr.NewPath()
		cr.MoveTo(x, bottom)
		cr.LineTo(x, bottom-h+rad)
		cr.Arc(x+rad, bottom-h+rad, rad, math.Pi, 1.5*math.Pi)
		cr.Arc(x+bar-rad, bottom-h+rad, rad, 1.5*math.Pi, 2*math.Pi)
		cr.LineTo(x+bar, bottom)
		cr.ClosePath()
		if b.current {
			cr.SetSourceRGBA(float64(accent.Red()), float64(accent.Green()), float64(accent.Blue()), 1)
		} else {
			cr.SetSourceRGBA(d.r, d.g, d.b, 0.35)
		}
		cr.Fill()
	}
	first, last := t.bars[0], t.bars[len(t.bars)-1]
	d.text(first.label, 0, bottom+2, 0, 0.6, false)
	if len(t.bars) > 1 {
		d.text(last.label, float64(width), bottom+2, 1, 0.6, false)
	}
}

func (t *tip) hide() {
	t.at = -1
	t.pop.Popdown()
}
