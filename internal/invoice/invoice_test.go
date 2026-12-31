package invoice

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var now = time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)

func seller() Company {
	return Company{Name: "Testowa & Spółka <sp. z o.o.>", NIP: "5265877635", Address1: "ul. Próbna 1", Address2: "00-001 Warszawa",
		Email: "a@example.com", Phone: "+48 600 000 000", NumberFormat: DefaultFormat, CorrectionFormat: DefaultCorrectionFormat,
		Accounts: []Account{{Currency: "PLN", Number: "61109010140000071219812874", SWIFT: "WBKPPLPP", Bank: "Bank"}, {Currency: "EUR", Number: "PL61109010140000071219812874"}}}
}

func polish() Client {
	return Client{Name: "Klient S.A.", IDKind: IDNIP, TaxID: "1111111111", Country: "PL", Address1: "ul. Długa 2", Email: "k@example.com"}
}

func german() Client {
	return Client{Name: "Kunde GmbH", IDKind: IDEU, TaxID: "123456789", Country: "DE", Address1: "Hauptstr. 1"}
}

func draft(buyer Client, currency string, lines ...Line) *Invoice {
	return &Invoice{Kind: Regular, Buyer: buyer, Currency: currency, Lines: lines, PaymentForm: "6", PaymentDays: 14}
}

// issue does what sending does to a draft, and checks the XML against the official schema.
func issue(t *testing.T, inv *Invoice, number string) string {
	t.Helper()
	if err := inv.Check("2026-12-05"); err != nil {
		t.Fatal(err)
	}
	inv.Number, inv.IssueDate, inv.Seller = number, "2026-12-05", seller()
	data, err := inv.BuildXML(now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := exec.LookPath("xmllint"); err != nil {
		t.Skip("xmllint is not installed")
	}
	file := filepath.Join(t.TempDir(), "fa.xml")
	os.WriteFile(file, data, 0o600)
	if out, err := exec.Command("xmllint", "--noout", "--nonet", "--schema", "testdata/fa3.xsd", file).CombinedOutput(); err != nil {
		t.Fatalf("not valid: %s\n%s", out, data)
	}
	inv.Delivery.KSeFNumber = "5265877635-20250826-0100001AF629-AF"
	inv.ID, inv.Status = 1, Accepted
	return string(data)
}

func has(t *testing.T, xml string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(xml, p) {
			t.Errorf("no %s in\n%s", p, xml)
		}
	}
}

func TestDomestic(t *testing.T) {
	inv := draft(polish(), "PLN",
		Line{"Usługa <A> & B", "1.5", "godz.", "99.99", "23", ""}, // 149.985 → 149.99
		Line{"Książka", "3", "szt.", "10", "5", ""},
		Line{"Posiłek", "2", "szt.", "12.345", "8", ""},
		Line{"Zero", "1", "szt.", "5", "0 KR", ""})
	inv.SplitPayment, inv.Notes = true, "Dziękujemy\nza współpracę"
	has(t, issue(t, inv, "FV/1/12/2026"), "<P_13_1>149.99</P_13_1><P_14_1>34.50</P_14_1>", "<P_13_2>24.69</P_13_2><P_14_2>1.98</P_14_2>",
		"<P_13_3>30.00</P_13_3><P_14_3>1.50</P_14_3>", "<P_13_6_1>5.00</P_13_6_1>", "<P_15>247.66</P_15>", "<P_18A>1</P_18A>",
		"<Termin>2026-12-19</Termin>", "<NrRB>61109010140000071219812874</NrRB>")
}

func TestExempt(t *testing.T) {
	inv := draft(polish(), "PLN", Line{"Usługa", "1", "szt.", "100", "zw", ""})
	if inv.Check("2026-12-05") == nil {
		t.Error("exempt without a basis passed")
	}
	inv.ExemptionBasis = "art. 113 ust. 1 ustawy o VAT"
	has(t, issue(t, inv, "FV/2/12/2026"), "<P_13_7>100.00</P_13_7>", "<P_19>1</P_19><P_19A>art. 113")
}

func TestForeign(t *testing.T) {
	inv := draft(german(), "EUR", Line{"Service", "10", "h", "50", "np II", ""})
	has(t, issue(t, inv, "FV/3/12/2026"), "<P_13_9>500.00</P_13_9>", "<P_18>1</P_18>", "<KodUE>DE</KodUE><NrVatUE>123456789</NrVatUE>", "<PrefiksPodatnika>PL")

	us := Client{Name: "Corp", IDKind: IDOther, TaxID: "12-3456789", Country: "US", Address1: "Main St"}
	inv = draft(us, "USD", Line{"Service", "1", "h", "50", "np I", ""})
	inv.ReverseCharge = true
	xml := issue(t, inv, "FV/4/12/2026")
	has(t, xml, "<P_13_8>50.00</P_13_8>", "<P_18>1</P_18>")
	if strings.Contains(xml, "KursWaluty") {
		t.Error("a rate that it has not got")
	}
	inv = draft(us, "USD", Line{"Service", "1", "h", "50", "np I", ""}) // the rate without VAT, as inFakt gives it
	inv.RateNBP = "3.6512"
	has(t, issue(t, inv, "FV/7/12/2026"), "<P_12>np I</P_12><KursWaluty>3.6512</KursWaluty>")

	inv = draft(polish(), "EUR", Line{"Usługa", "1", "szt.", "100", "23", ""})
	inv.RateNBP = "4.2537"
	has(t, issue(t, inv, "FV/5/12/2026"), "<P_14_1>23.00</P_14_1><P_14_1W>97.84</P_14_1W>", "<KursWaluty>4.2537</KursWaluty>")

	inv = draft(Client{Name: "Jan Kowalski", IDKind: IDNone, Country: "PL", Address1: "Wieś 1"}, "PLN", Line{"Usługa", "1", "szt.", "100", "23", ""})
	inv.PaymentForm = "1"
	has(t, issue(t, inv, "FV/6/12/2026"), "<BrakID>1</BrakID>", "<FormaPlatnosci>1</FormaPlatnosci>")
}

func TestCorrections(t *testing.T) {
	inv := draft(polish(), "PLN", Line{"A", "10", "szt.", "100", "23", ""}, Line{"B", "1", "szt.", "50", "8", ""})
	issue(t, inv, "FV/1/12/2026")

	kor := inv.Correct()
	kor.Corrected.Reason = "Błędna ilość"
	if kor.Check("2026-12-05") == nil {
		t.Error("a correction without changes passed")
	}
	kor.Lines[0].Quantity = "8"
	has(t, issue(t, kor, "KOR/1/12/2026"), "<P_13_1>-200.00</P_13_1><P_14_1>-46.00</P_14_1>", "<P_15>-246.00</P_15>", "<P_13_2>0.00</P_13_2>",
		"<StanPrzed>1</StanPrzed>", "<NrWierszaFa>4</NrWierszaFa>", "<NrFaKorygowanej>FV/1/12/2026</NrFaKorygowanej>")
	if inv.Lines[0].Quantity != "10" {
		t.Error("the correction changed the original")
	}

	// The second one starts from the first, but names the original. It goes to zero.
	second := kor.Correct()
	second.Corrected.Reason = "Zwrot"
	second.Lines = nil
	has(t, issue(t, second, "KOR/2/12/2026"), "<P_13_1>-800.00</P_13_1>", "<P_15>-1038.00</P_15>", "<NrFaKorygowanej>FV/1/12/2026</NrFaKorygowanej>")

	// Only the buyer's address.
	addr := inv.Correct()
	addr.Corrected.Reason = "Adres"
	addr.Buyer.Address1 = "ul. Krótka 3"
	x := issue(t, addr, "KOR/3/12/2026")
	has(t, x, "<Podmiot2K>", "<P_15>0.00</P_15>")
	if strings.Contains(x, "<FaWiersz>") {
		t.Error("lines in a correction of the address")
	}
	addr.Buyer.TaxID = "5265877635"
	if addr.Check("2026-12-05") == nil {
		t.Error("a corrected NIP passed")
	}

	// An invoice from before KSeF.
	old := inv.Correct()
	old.Corrected.Reason, old.Corrected.KSeFNumber, old.Lines[0].Price = "Rabat", "", "90"
	has(t, issue(t, old, "KOR/5/12/2026"), "<NrKSeFN>1</NrKSeFN></DaneFaKorygowanej>")

	// In another currency, with the rate of the original.
	eur := draft(polish(), "EUR", Line{"A", "1", "szt.", "100", "23", ""})
	eur.RateNBP = "4.25"
	issue(t, eur, "FV/2/12/2026")
	k := eur.Correct()
	k.Corrected.Reason, k.Corrected.Effect = "Rabat", "2"
	k.Lines[0].Price = "90"
	has(t, issue(t, k, "KOR/4/12/2026"), "<P_14_1>-2.30</P_14_1><P_14_1W>-9.77</P_14_1W>")
}

func TestNumbers(t *testing.T) {
	used := []string{"FV/1/12/2026", "FV/9/12/2026", "FV/10/12/2026", "FV/50/11/2026", "inny"}
	if n := NextNumber(DefaultFormat, now, used); n != "FV/11/12/2026" {
		t.Error(n)
	}
	if n := NextNumber("{nr}/{rrrr}", now, nil); n != "1/2026" {
		t.Error(n)
	}
	for _, bad := range []string{"FV/{mm}/{rrrr}", "FV/{nr}", "{nr}/{rrrr}/{x}"} {
		if CheckFormat(bad) == nil {
			t.Error(bad, "passed")
		}
	}
}

func TestDecimals(t *testing.T) {
	for in, want := range map[string]string{"1 234,50": "1234.5", "0": "0", ",5": "0.5", "007": "7", "-0,0": "0", "1 000": "1000"} {
		if got, err := ParseDecimal(in, 2); got != want || err != nil {
			t.Error(in, got, err)
		}
	}
	for _, bad := range []string{"", "a", "1.2.3", "1,234", "-", "1e5"} {
		if got, err := ParseDecimal(bad, 2); err == nil {
			t.Error(bad, "gave", got)
		}
	}
	if s := Amount(-123456789).Polish(); s != "-1 234 567,89" {
		t.Error(s)
	}
	if a := (Line{Quantity: "-1", Price: "0.005"}).Net(); a != -1 {
		t.Error(a)
	}
}

func TestChecks(t *testing.T) {
	if !ValidNIP("5265877635") || ValidNIP("5265877636") || !ValidNIP(RandomNIP()) {
		t.Error("NIP")
	}
	if !ValidIBAN("61109010140000071219812874") || ValidIBAN("61109010140000071219812875") || !ValidIBAN("DE89370400440532013000") {
		t.Error("IBAN")
	}
}

func TestTemplate(t *testing.T) {
	tpl := Template{Day: 31, LastRun: "2026-10", Invoice: *draft(polish(), "PLN", Line{"Abonament {miesiąc} {rrrr}", "1", "szt.", "1", "23", ""})}
	if tpl.Due(now) || !tpl.Due(time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)) {
		t.Error("due")
	}
	if n := tpl.Make(now).Lines[0].Name; n != "Abonament grudzień 2026" {
		t.Error(n)
	}
}

func TestAccountFor(t *testing.T) {
	s := seller()
	s.Accounts = append(s.Accounts, Account{Currency: "PLN", Number: "PL27114020040000300201355387", Bank: "Drugi"})
	inv := draft(polish(), "PLN")
	if a := s.AccountFor(inv); a == nil || a.Bank != "Bank" {
		t.Errorf("first in PLN: %+v", a)
	}
	inv.Account = "PL27114020040000300201355387"
	if a := s.AccountFor(inv); a == nil || a.Bank != "Drugi" {
		t.Errorf("chosen: %+v", a)
	}
	if err := inv.CheckAccount(&s); err != nil {
		t.Error(err)
	}
	inv.Account = "PL61109010140000071219812875"
	if a := s.AccountFor(inv); a != nil || inv.CheckAccount(&s) == nil {
		t.Error("an account that is gone is used")
	}
	if !SameAccount("61 1090 1014 0000 0712 1981 2874", "PL61109010140000071219812874") || SameAccount("61109010140000071219812874", "27114020040000300201355387") {
		t.Error("SameAccount")
	}
	inv.Account = "PL27114020040000300201355387"
	inv.Number, inv.IssueDate, inv.Seller = "FV/1", "2026-12-05", s
	inv.Lines = []Line{{Name: "x", Quantity: "1", Unit: "szt.", Price: "10", Rate: "23"}}
	data, err := inv.BuildXML(now)
	if err != nil || !strings.Contains(string(data), "<NrRB>PL27114020040000300201355387</NrRB>") || !strings.Contains(string(data), "Drugi") {
		t.Errorf("%v %s", err, data)
	}
}

func TestNotes(t *testing.T) {
	long := strings.Repeat("słowo ", 60) // 360 characters
	inv := draft(polish(), "PLN", Line{"Usługa", "1", "szt.", "100", "23", ""})
	inv.Notes = "Pierwsza linia & <coś>\n\n" + long + "\n" + strings.Repeat("x", 300)
	xml := issue(t, inv, "FV/1/12/2026")
	has(t, xml, "<DodatkowyOpis><Klucz>Uwagi</Klucz><Wartosc>Pierwsza linia &amp; &lt;coś&gt;</Wartosc></DodatkowyOpis>")
	if n := strings.Count(xml, "<DodatkowyOpis>"); n != 5 { // a line, the long one in two, the word in two
		t.Errorf("%d parts in\n%s", n, xml)
	}
	if strings.Contains(xml, "Stopka") {
		t.Error("the notes are in the footer")
	}
	for _, p := range noteParts(inv.Notes) {
		if n := len([]rune(p)); n > 256 || n == 0 {
			t.Errorf("a part of %d characters", n)
		}
	}
}

func TestPKWiU(t *testing.T) {
	inv := draft(polish(), "PLN", Line{Name: "Programowanie", Quantity: "1", Unit: "szt.", Price: "100", Rate: "23", PKWiU: "62.01.11"})
	has(t, issue(t, inv, "FV/1/12/2026"), "<P_7>Programowanie</P_7><PKWiU>62.01.11</PKWiU><P_8A>")
	inv.Lines[0].PKWiU = strings.Repeat("1", 51)
	if inv.Check("2026-12-05") == nil {
		t.Error("a PKWiU over 50 characters passed")
	}
}
