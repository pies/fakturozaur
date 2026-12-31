// Package pdf draws invoices.
package pdf

import (
	"bytes"
	_ "embed"
	"fmt"
	"strings"
	"time"

	"codeberg.org/go-pdf/fpdf"
	"github.com/skip2/go-qrcode"

	"faktury/internal/invoice"
	"faktury/internal/ksef"
)

//go:embed fonts/LiberationSans-Regular.ttf
var regular []byte

//go:embed fonts/LiberationSans-Bold.ttf
var bold []byte

const (
	left, right, top, bottom = 15.0, 195.0, 15.0, 280.0
	width                    = right - left
)

type page struct {
	*fpdf.Fpdf
	language string
}

// t is a label in the invoice's language, or in both.
func (p *page) t(polish, english string) string {
	switch {
	case p.language == "en":
		return english
	case p.language == "pl+en" && polish != english:
		return polish + " / " + english
	}
	return polish
}

// number writes a decimal: 1 234,50, or 1,234.50 on an English invoice.
func (p *page) number(s string) string {
	s = invoice.PolishNumber(s)
	if p.language == "en" {
		s = strings.NewReplacer("\u00a0", ",", ",", ".").Replace(s)
	}
	return s
}

func (p *page) money(a invoice.Amount) string { return p.number(a.String()) }

func (p *page) date(iso string) string {
	if d, err := time.Parse(time.DateOnly, iso); err == nil && p.language != "en" {
		return d.Format("02.01.2006")
	}
	return iso
}

func (p *page) font(size float64, strong bool) {
	style := ""
	if strong {
		style = "B"
	}
	p.SetFont("sans", style, size)
}

func (p *page) gray(v int) { p.SetTextColor(v, v, v) }

// room starts a new page if there is less than h left.
func (p *page) room(h float64) bool {
	if p.GetY()+h <= bottom {
		return false
	}
	p.AddPage()
	p.SetY(top)
	return true
}

// Render draws an invoice. A draft becomes a preview that says it is no invoice.
func Render(inv *invoice.Invoice, c *invoice.Company) ([]byte, error) {
	if inv.IssueDate == "" { // a preview: the date it gets if it is sent today
		today := *inv
		today.IssueDate = time.Now().Format(time.DateOnly)
		inv = &today
	}
	p := &page{Fpdf: fpdf.New("P", "mm", "A4", ""), language: inv.Language}
	p.AddUTF8FontFromBytes("sans", "", regular)
	p.AddUTF8FontFromBytes("sans", "B", bold)
	p.SetMargins(left, top, 210-right)
	p.SetAutoPageBreak(false, 0)
	p.AliasNbPages("")
	p.SetFooterFunc(func() {
		p.SetXY(left, 287)
		p.font(7, false)
		p.gray(130)
		p.CellFormat(width/2, 4, inv.Number, "", 0, "L", false, 0, "")
		p.CellFormat(width/2, 4, fmt.Sprintf("%s %d / {nb}", p.t("Strona", "Page"), p.PageNo()), "", 0, "R", false, 0, "")
		p.gray(0)
	})
	draft := inv.Status != invoice.Accepted
	seller := inv.Seller
	if inv.Status == invoice.Draft {
		seller = *c
	}
	title := p.t("Faktura", "Invoice")
	if inv.Corrected != nil {
		title = p.t("Faktura korygująca", "Correction invoice")
	}
	p.SetTitle(strings.TrimSpace(title+" "+inv.Number), true)
	p.SetAuthor(seller.Name, true)
	p.SetCreator("Fakturozaur", true)
	p.AddPage()

	if draft {
		p.SetFillColor(255, 236, 190)
		p.font(9, true)
		p.CellFormat(width, 8, p.t("PODGLĄD – to nie jest faktura", "PREVIEW – this is not an invoice"), "", 1, "C", true, 0, "")
		p.Ln(3)
	} else if c.Env == invoice.Test {
		p.SetFillColor(255, 236, 190)
		p.font(9, true)
		p.CellFormat(width, 8, p.t("TEST – faktura bez mocy prawnej", "TEST – not a valid invoice"), "", 1, "C", true, 0, "")
		p.Ln(3)
	}

	p.header(inv, title)
	p.parties(inv, &seller)
	if k := inv.Corrected; k != nil {
		p.corrected(inv, k)
	}
	if k := inv.Corrected; k != nil && inv.LinesChanged() {
		p.lines(p.t("Przed korektą", "Before"), k.Lines)
		p.lines(p.t("Po korekcie", "After"), inv.Lines)
	} else if k == nil {
		p.lines("", inv.Lines)
	}
	p.sums(inv)
	p.payment(inv, &seller)
	p.remarks(inv, &seller)
	if !draft {
		if err := p.code(inv, c.Env); err != nil {
			return nil, err
		}
	}
	var out bytes.Buffer
	err := p.Output(&out)
	return out.Bytes(), err
}

func (p *page) header(inv *invoice.Invoice, title string) {
	y := p.GetY()
	p.font(16, true)
	p.SetXY(left, y)
	p.MultiCell(105, 7, title, "", "L", false)
	if inv.Number != "" {
		p.font(13, false)
		p.MultiCell(105, 7, inv.Number, "", "L", false)
	}
	end := p.GetY()
	rows := [][2]string{{p.t("Data wystawienia", "Issue date"), p.date(inv.IssueDate)}}
	if inv.SaleDate != "" && inv.SaleDate != inv.IssueDate {
		rows = append(rows, [2]string{p.t("Data sprzedaży", "Sale date"), p.date(inv.SaleDate)})
	}
	p.SetY(y + 1)
	p.pairs(rows)
	p.SetY(max(end, p.GetY()) + 6)
}

// pairs writes names and values at the right of the header, the values aligned right. The
// names get as much room as the longest needs; a value too long for the rest goes under its name.
func (p *page) pairs(rows [][2]string) {
	const gap = 4.0
	names, values := 0.0, 0.0
	for _, r := range rows {
		p.font(8.5, false)
		names = max(names, p.GetStringWidth(r[0])+2)
		p.font(8.5, true)
		values = max(values, p.GetStringWidth(r[1])+2)
	}
	x := max(right-names-gap-values, left+110) // the title has the left 105 mm
	for _, r := range rows {
		p.SetX(x)
		p.font(8.5, false)
		p.gray(100)
		p.font(8.5, true)
		under := p.GetStringWidth(r[1])+2 > right-x-names-gap
		p.font(8.5, false)
		if under {
			p.CellFormat(right-x, 5, r[0], "", 1, "L", false, 0, "")
			p.SetX(x)
		} else {
			p.CellFormat(names+gap, 5, r[0], "", 0, "L", false, 0, "")
		}
		p.gray(0)
		p.font(8.5, true)
		p.CellFormat(right-p.GetX(), 5, r[1], "", 1, "R", false, 0, "")
	}
}

func (p *page) party(x, y float64, title, name string, rest ...string) float64 {
	const w = 86
	p.SetXY(x, y)
	p.font(8, false)
	p.gray(100)
	p.CellFormat(w, 5, title, "B", 2, "L", false, 0, "")
	p.gray(0)
	p.SetXY(x, y+6.5)
	p.font(10, true)
	p.MultiCell(w, 5, name, "", "L", false)
	p.font(9, false)
	for _, s := range rest {
		if s != "" {
			p.SetX(x)
			p.MultiCell(w, 4.5, s, "", "L", false)
		}
	}
	return p.GetY()
}

func (p *page) nip() string {
	if p.language == "en" {
		return "Tax ID (NIP): "
	}
	return "NIP: "
}

func (p *page) taxID(c *invoice.Client) string {
	switch c.IDKind {
	case invoice.IDNIP:
		return p.nip() + c.TaxID
	case invoice.IDEU:
		return p.t("VAT UE", "EU VAT") + ": " + c.EUPrefix() + c.TaxID
	case invoice.IDOther:
		return p.t("Nr podatkowy", "Tax ID") + ": " + c.TaxID
	}
	return ""
}

func country(code string) string {
	if code == "PL" {
		return ""
	}
	return code
}

func (p *page) parties(inv *invoice.Invoice, s *invoice.Company) {
	y := p.GetY()
	nip := p.nip() + s.NIP
	if inv.Uses("np II", "0 WDT") {
		nip = p.t("VAT UE", "EU VAT") + ": PL" + s.NIP
	}
	a := p.party(left, y, p.t("Sprzedawca", "Seller"), s.Name, s.Address1, s.Address2, nip, s.Email, s.Phone)
	b := &inv.Buyer
	e := p.party(right-86, y, p.t("Nabywca", "Buyer"), b.Name, b.Address1, b.Address2, country(b.Country), p.taxID(b), b.Email)
	p.SetY(max(a, e) + 6)
}

func ksefNumber(k *invoice.Corrected) string {
	if k.KSeFNumber == "" {
		return ""
	}
	return ", KSeF " + k.KSeFNumber
}

func (p *page) corrected(inv *invoice.Invoice, k *invoice.Corrected) {
	p.font(9, false)
	p.MultiCell(width, 4.8, fmt.Sprintf("%s: %s, %s%s", p.t("Dotyczy faktury", "Corrects invoice"), k.Number, p.date(k.IssueDate), ksefNumber(k)), "", "L", false)
	p.MultiCell(width, 4.8, p.t("Przyczyna korekty", "Reason")+": "+k.Reason, "", "L", false)
	if inv.BuyerChanged() {
		b := &k.Buyer
		parts := []string{b.Name, b.Address1, b.Address2, country(b.Country)}
		old := ""
		for _, s := range parts {
			if s != "" {
				old += ", " + s
			}
		}
		p.MultiCell(width, 4.8, p.t("Dane nabywcy przed korektą", "Buyer before")+": "+old[2:], "", "L", false)
	}
	p.Ln(4)
}

var columns = []struct {
	polish, english string
	w               float64
	align           string
}{
	{"Lp.", "No.", 9, "C"},
	{"Nazwa", "Description", 70, "L"},
	{"Ilość", "Qty", 17, "R"},
	{"J.m.", "Unit", 16, "L"},
	{"Cena netto", "Net price", 25, "R"},
	{"VAT", "VAT", 15, "C"},
	{"Wartość netto", "Net value", 28, "R"},
}

func (p *page) tableHead() {
	p.SetFillColor(238, 238, 238)
	p.font(7.5, true)
	h := 6.5
	y := p.GetY()
	if p.language == "pl+en" {
		h = 9
	}
	p.Rect(left, y, width, h, "F")
	x := left
	for _, c := range columns {
		p.SetXY(x, y+1)
		first := c.polish
		if p.language == "en" {
			first = c.english
		}
		p.CellFormat(c.w, 4, first, "", 0, c.align, false, 0, "")
		if p.language == "pl+en" && c.english != c.polish {
			p.SetXY(x, y+4.5)
			p.CellFormat(c.w, 4, c.english, "", 0, c.align, false, 0, "")
		}
		x += c.w
	}
	p.SetY(y + h + 0.5)
}

func (p *page) lines(title string, lines []invoice.Line) {
	p.room(30)
	if title != "" {
		p.font(9, true)
		p.CellFormat(width, 6, title, "", 1, "L", false, 0, "")
	}
	p.tableHead()
	p.SetDrawColor(210, 210, 210)
	for i, l := range lines {
		price := l.Price
		if _, frac, _ := strings.Cut(price, "."); len(frac) < 2 { // prices have at least grosze
			whole, _, _ := strings.Cut(price, ".")
			price = whole + "." + (frac + "00")[:2]
		}
		name := l.Name
		if l.PKWiU != "" {
			name += "\nPKWiU " + l.PKWiU
		}
		cells := []string{fmt.Sprint(i + 1), name, p.number(l.Quantity), l.Unit, p.number(price),
			invoice.FindRate(l.Rate).Short, p.money(l.Net())}
		p.font(8.5, false)
		high := 1
		for j, s := range cells {
			high = max(high, len(p.SplitText(s, columns[j].w-2)))
		}
		h := float64(high)*4.3 + 2
		if p.room(h) {
			p.tableHead()
			p.font(8.5, false)
		}
		y, x := p.GetY(), left
		for j, s := range cells {
			for n, part := range p.SplitText(s, columns[j].w-2) {
				p.SetXY(x, y+1+float64(n)*4.3)
				p.CellFormat(columns[j].w, 4.3, part, "", 0, columns[j].align, false, 0, "")
			}
			x += columns[j].w
		}
		p.Line(left, y+h, right, y+h)
		p.SetY(y + h)
	}
	if len(lines) == 0 {
		p.font(8.5, false)
		p.CellFormat(width, 6, p.t("brak pozycji", "no items"), "", 1, "C", false, 0, "")
	}
	p.SetDrawColor(0, 0, 0)
	p.Ln(5)
}

func (p *page) sums(inv *invoice.Invoice) {
	t := inv.Totals()
	if inv.Corrected != nil && !inv.LinesChanged() {
		t = invoice.Totals{}
	}
	p.room(float64(len(t.Sums))*5 + 32)
	const x = 95.0
	cell := func(vals [4]string, strong bool) {
		p.SetX(x)
		p.font(8.5, strong)
		for i, w := range []float64{25, 25, 25, 25} {
			p.CellFormat(w, 5, vals[i], "", 0, "R", false, 0, "")
		}
		p.Ln(5)
	}
	if len(t.Sums) > 0 {
		p.gray(100)
		cell([4]string{"VAT", p.t("Netto", "Net"), p.t("VAT", "Tax"), p.t("Brutto", "Gross")}, false)
		p.gray(0)
		for _, s := range t.Sums {
			cell([4]string{s.Rate.Short, p.money(s.Net), p.money(s.VAT), p.money(s.Net + s.VAT)}, false)
		}
		cell([4]string{p.t("Razem", "Total"), p.money(t.Net), p.money(t.VAT), p.money(t.Gross)}, true)
	}
	if inv.NeedsRate() {
		s := p.t("VAT w PLN: po kursie NBP", "VAT in PLN: at the NBP rate")
		if inv.RateNBP != "" {
			s = fmt.Sprintf("%s: %s (1 %s = %s PLN, NBP %s, %s)", p.t("VAT w PLN", "VAT in PLN"), p.money(t.VATPLN), inv.Currency,
				p.number(inv.RateNBP), inv.RateTable, p.date(inv.RateDate))
		}
		p.font(8, false)
		p.SetX(left)
		p.CellFormat(width, 5, s, "", 1, "R", false, 0, "")
	} else if inv.ShowsRate() && inv.RateNBP != "" {
		s := fmt.Sprintf("%s: 1 %s = %s PLN (NBP %s, %s)", p.t("Kurs waluty", "Exchange rate"), inv.Currency,
			p.number(inv.RateNBP), inv.RateTable, p.date(inv.RateDate))
		p.font(8, false)
		p.SetX(left)
		p.CellFormat(width, 5, s, "", 1, "R", false, 0, "")
	}
	if inv.Corrected != nil { // what the amount was and is
		p.Ln(1)
		for _, r := range []struct {
			label  string
			amount invoice.Amount
			strong bool
		}{{p.t("Kwota przed korektą", "Amount before correction"), inv.Before().Gross, false},
			{p.t("Kwota po korekcie", "Amount after correction"), inv.After().Gross, true}} {
			p.SetX(x)
			p.font(8.5, r.strong)
			p.CellFormat(right-x-30, 5, r.label, "", 0, "R", false, 0, "")
			p.CellFormat(30, 5, p.money(r.amount)+" "+inv.Currency, "", 1, "R", false, 0, "")
		}
	}
	p.Ln(2)
	label := p.t("Do zapłaty", "Amount due")
	amount := t.Gross
	if inv.Corrected != nil {
		label = p.t("Zmiana kwoty", "Change of amount")
	}
	p.SetFillColor(238, 238, 238)
	y := p.GetY()
	p.Rect(x, y, right-x, 10, "F")
	p.SetXY(x+2, y+2.5)
	p.font(9.5, true)
	p.CellFormat(48, 5, label, "", 0, "L", false, 0, "")
	p.font(12, true)
	p.CellFormat(right-x-52, 5, p.money(amount)+" "+inv.Currency, "", 0, "R", false, 0, "")
	p.SetY(y + 15)
}

func (p *page) payment(inv *invoice.Invoice, s *invoice.Company) {
	p.room(30)
	var rows []string
	for _, f := range invoice.PaymentForms {
		if f.Code == inv.PaymentForm {
			rows = append(rows, p.t("Forma płatności", "Payment")+": "+p.t(f.Label, f.English))
		}
	}
	if inv.PaymentForm == "6" {
		if due := inv.DueDate(); due != "" {
			rows = append(rows, p.t("Termin płatności", "Due date")+": "+p.date(due))
		} else {
			rows = append(rows, fmt.Sprintf("%s: %d", p.t("Dni na płatność", "Days to pay"), inv.PaymentDays))
		}
		if a := s.AccountFor(inv); a != nil {
			rows = append(rows, p.t("Rachunek", "Account")+": "+spaced(a.Number))
			if a.SWIFT != "" {
				rows = append(rows, "SWIFT: "+a.SWIFT)
			}
			if a.Bank != "" {
				rows = append(rows, "Bank: "+a.Bank)
			}
		}
	}
	p.font(9, false)
	for _, r := range rows {
		p.MultiCell(width, 4.8, r, "", "L", false)
	}
	p.Ln(3)
}

func spaced(account string) string {
	first := 4
	if strings.Trim(account, "0123456789") == "" {
		first = 2
	}
	out := account[:first]
	for rest := account[first:]; rest != ""; {
		n := min(4, len(rest))
		out += " " + rest[:n]
		rest = rest[n:]
	}
	return out
}

func (p *page) remarks(inv *invoice.Invoice, s *invoice.Company) {
	var rows []string
	if inv.IsReverseCharge() {
		rows = append(rows, p.t("Odwrotne obciążenie", "Reverse charge"))
	}
	if inv.SplitPayment {
		rows = append(rows, p.t("Mechanizm podzielonej płatności", "Split payment (mechanizm podzielonej płatności)"))
	}
	if s.CashMethod {
		rows = append(rows, p.t("Metoda kasowa", "Cash accounting"))
	}
	if inv.Uses("zw") {
		rows = append(rows, p.t("Podstawa zwolnienia z VAT", "VAT exemption")+": "+inv.ExemptionBasis)
	}
	p.font(9, false)
	for _, r := range append(rows, strings.Split(inv.Notes, "\n")...) {
		for _, l := range p.SplitText(r, width-2) {
			p.room(4.8)
			p.CellFormat(width, 4.8, l, "", 1, "L", false, 0, "")
		}
	}
	p.Ln(4)
}

// code draws the QR code with the KSeF number under it.
func (p *page) code(inv *invoice.Invoice, env invoice.Env) error {
	link := ksef.Link(env, inv.Seller.NIP, inv.IssueDate, inv.XML)
	q, err := qrcode.New(link, qrcode.Medium)
	if err != nil {
		return err
	}
	q.DisableBorder = true
	const size = 34.0
	p.room(size + 10)
	y := p.GetY() + 2
	bits := q.Bitmap()
	dot := size / float64(len(bits))
	p.SetFillColor(0, 0, 0)
	for r, row := range bits {
		for c := 0; c < len(row); c++ {
			if from := c; row[c] { // a run at once, so that no hairlines show
				for c < len(row) && row[c] {
					c++
				}
				p.Rect(left+float64(from)*dot, y+float64(r)*dot, float64(c-from)*dot, dot+0.02, "F")
			}
		}
	}
	p.LinkString(left, y, size, size, link)
	p.SetXY(left, y+size+1.5)
	p.font(8, true)
	p.CellFormat(width, 4, inv.Delivery.KSeFNumber, "", 0, "L", false, 0, "")
	p.SetXY(left+size+6, y+4)
	p.font(9, true)
	p.CellFormat(100, 5, p.t("Sprawdź fakturę w KSeF", "Check the invoice in KSeF"), "", 2, "L", false, 0, "")
	p.font(8, false)
	p.gray(80)
	p.MultiCell(right-left-size-6, 4.3, p.t("Zeskanuj kod albo otwórz stronę", "Scan the code or open the page")+":\n"+link, "", "L", false)
	p.gray(0)
	return nil
}
