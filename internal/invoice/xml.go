package invoice

import (
	"encoding/xml"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const namespace = "http://crd.gov.pl/wzor/2025/06/25/13775/"

type writer struct{ strings.Builder }

// clean drops the characters KSeF refuses.
func clean(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return r
		case r < 0x20, r >= 0x7f && r <= 0x9f, r >= 0xfdd0 && r <= 0xfdef, r&0xfffe == 0xfffe, r == 0xfffd:
			return -1
		}
		return r
	}, s))
}

// put writes an element, unless its value is empty.
// noteParts splits the notes into the parts that DodatkowyOpis takes: a line each, of up to 256
// characters, broken between words where it can be.
func noteParts(notes string) []string {
	const most = 256
	var parts []string
	for _, line := range strings.Split(clean(notes), "\n") {
		words := strings.Fields(line)
		part := ""
		for _, word := range words {
			for len([]rune(word)) > most { // a very long word, cut
				if part != "" {
					parts, part = append(parts, part), ""
				}
				r := []rune(word)
				parts, word = append(parts, string(r[:most])), string(r[most:])
			}
			switch {
			case part == "":
				part = word
			case len([]rune(part))+1+len([]rune(word)) <= most:
				part += " " + word
			default:
				parts, part = append(parts, part), word
			}
		}
		if part != "" {
			parts = append(parts, part)
		}
	}
	return parts
}

func (w *writer) put(name, value string) {
	if value = clean(value); value == "" {
		return
	}
	w.WriteString("<" + name + ">")
	xml.EscapeText(w, []byte(value))
	w.WriteString("</" + name + ">")
}

func (w *writer) in(name string, f func()) {
	w.WriteString("<" + name + ">")
	f()
	w.WriteString("</" + name + ">")
}

func yesNo(b bool) string {
	if b {
		return "1"
	}
	return "2"
}

func (w *writer) address(country, l1, l2 string) {
	w.in("Adres", func() {
		w.put("KodKraju", country)
		w.put("AdresL1", l1)
		w.put("AdresL2", l2)
	})
}

func (w *writer) buyer(c *Client) {
	w.in("DaneIdentyfikacyjne", func() {
		switch c.IDKind {
		case IDNIP:
			w.put("NIP", c.TaxID)
		case IDEU:
			w.put("KodUE", c.EUPrefix())
			w.put("NrVatUE", c.TaxID)
		case IDOther:
			w.put("KodKraju", c.Country)
			w.put("NrID", c.TaxID)
		default:
			w.put("BrakID", "1")
		}
		w.put("Nazwa", c.Name)
	})
	w.address(c.Country, c.Address1, c.Address2)
}

// line writes a position and returns the number of the next.
func (w *writer) line(n int, l Line, rateNBP string, before bool) int {
	w.in("FaWiersz", func() {
		w.put("NrWierszaFa", strconv.Itoa(n))
		w.put("P_7", l.Name)
		w.put("PKWiU", l.PKWiU)
		w.put("P_8A", l.Unit)
		w.put("P_8B", l.Quantity)
		w.put("P_9A", l.Price)
		w.put("P_11", l.Net().String())
		w.put("P_12", l.Rate)
		w.put("KursWaluty", rateNBP) // empty: not put
		if before {
			w.put("StanPrzed", "1")
		}
	})
	return n + 1
}

// BuildXML is the invoice as an FA(3) document. The invoice has its number, date and seller.
func (inv *Invoice) BuildXML(now time.Time) ([]byte, error) {
	if inv.Number == "" || inv.IssueDate == "" || inv.Seller.NIP == "" {
		return nil, fmt.Errorf("faktura nie ma numeru, daty albo sprzedawcy")
	}
	if inv.NeedsRate() && inv.RateNBP == "" {
		return nil, fmt.Errorf("brakuje kursu NBP dla %s", inv.Currency)
	}
	rateNBP := ""
	if inv.ShowsRate() {
		rateNBP = inv.RateNBP
	}
	w := &writer{}
	w.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n" + `<Faktura xmlns="` + namespace + `">`)
	w.in("Naglowek", func() {
		w.WriteString(`<KodFormularza kodSystemowy="FA (3)" wersjaSchemy="1-0E">FA</KodFormularza>`)
		w.put("WariantFormularza", "3")
		w.put("DataWytworzeniaFa", now.UTC().Format("2006-01-02T15:04:05Z"))
		w.put("SystemInfo", "Fakturozaur")
	})
	s := &inv.Seller
	w.in("Podmiot1", func() {
		if inv.Uses("np II", "0 WDT") {
			w.put("PrefiksPodatnika", "PL")
		}
		w.in("DaneIdentyfikacyjne", func() {
			w.put("NIP", s.NIP)
			w.put("Nazwa", s.Name)
		})
		w.address("PL", s.Address1, s.Address2)
		if s.Email+s.Phone != "" {
			w.in("DaneKontaktowe", func() {
				w.put("Email", s.Email)
				w.put("Telefon", s.Phone)
			})
		}
	})
	w.in("Podmiot2", func() {
		w.buyer(&inv.Buyer)
		if inv.Buyer.Email != "" {
			w.in("DaneKontaktowe", func() { w.put("Email", inv.Buyer.Email) })
		}
		if inv.BuyerChanged() {
			w.put("IDNabywcy", "1")
		}
		w.put("JST", "2")
		w.put("GV", "2")
	})
	w.in("Fa", func() {
		w.put("KodWaluty", inv.Currency)
		w.put("P_1", inv.IssueDate)
		w.put("P_2", inv.Number)
		if inv.SaleDate != inv.IssueDate {
			w.put("P_6", inv.SaleDate)
		}
		inv.sums(w)
		inv.annotations(w)
		w.put("RodzajFaktury", string(inv.Kind))
		if k := inv.Corrected; k != nil {
			w.put("PrzyczynaKorekty", k.Reason)
			w.put("TypKorekty", k.Effect)
			w.in("DaneFaKorygowanej", func() {
				w.put("DataWystFaKorygowanej", k.IssueDate)
				w.put("NrFaKorygowanej", k.Number)
				if k.KSeFNumber != "" {
					w.put("NrKSeF", "1")
					w.put("NrKSeFFaKorygowanej", k.KSeFNumber)
				} else {
					w.put("NrKSeFN", "1") // issued outside KSeF
				}
			})
			if inv.BuyerChanged() {
				w.in("Podmiot2K", func() {
					w.buyer(&k.Buyer)
					w.put("IDNabywcy", "1")
				})
			}
		}
		for _, part := range noteParts(inv.Notes) { // shown as "Dodatkowe informacje"
			w.in("DodatkowyOpis", func() {
				w.put("Klucz", "Uwagi")
				w.put("Wartosc", part)
			})
		}
		n := 1
		if inv.LinesChanged() {
			for _, l := range inv.Corrected.Lines {
				n = w.line(n, l, rateNBP, true)
			}
		}
		if inv.Corrected == nil || inv.LinesChanged() {
			for _, l := range inv.Lines {
				n = w.line(n, l, rateNBP, false)
			}
		}
		w.in("Platnosc", func() {
			if due := inv.DueDate(); due != "" {
				w.in("TerminPlatnosci", func() { w.put("Termin", due) })
			}
			w.put("FormaPlatnosci", inv.PaymentForm)
			if a := s.AccountFor(inv); a != nil && inv.PaymentForm == "6" {
				w.in("RachunekBankowy", func() {
					w.put("NrRB", a.Number)
					w.put("SWIFT", a.SWIFT)
					w.put("NazwaBanku", a.Bank)
				})
			}
		})
	})
	w.WriteString("</Faktura>")
	return []byte(w.String()), nil
}

func (inv *Invoice) sums(w *writer) {
	t := inv.Totals()
	if inv.Corrected != nil && !inv.LinesChanged() {
		t = Totals{}
	}
	for _, s := range t.Sums { // in the order of the schema, as Rates is
		w.put(s.Rate.net, s.Net.String())
		if s.Rate.vat != "" {
			w.put(s.Rate.vat, s.VAT.String())
			if inv.NeedsRate() {
				w.put(s.Rate.vat+"W", s.VATPLN.String())
			}
		}
	}
	w.put("P_15", t.Gross.String())
}

func (inv *Invoice) annotations(w *writer) {
	w.in("Adnotacje", func() {
		w.put("P_16", yesNo(inv.Seller.CashMethod))
		w.put("P_17", "2")
		w.put("P_18", yesNo(inv.IsReverseCharge()))
		w.put("P_18A", yesNo(inv.SplitPayment))
		w.in("Zwolnienie", func() {
			if inv.Uses("zw") {
				w.put("P_19", "1")
				w.put("P_19A", inv.ExemptionBasis)
			} else {
				w.put("P_19N", "1")
			}
		})
		w.in("NoweSrodkiTransportu", func() { w.put("P_22N", "1") })
		w.put("P_23", "2")
		w.in("PMarzy", func() { w.put("P_PMarzyN", "1") })
	})
}
