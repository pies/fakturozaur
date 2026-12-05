package office

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"faktury/internal/infakt"
	"faktury/internal/invoice"
)

// The answers are the examples of inFakt's documentation, shortened.
const (
	docService = `{"id":1,"name":"Usługa programistyczna","tax_symbol":"23","unit":"godz.","quantity":1,"unit_net_price":%d,"net_price":1,"gross_price":1,"tax_price":1,"discount":"0.0","gtu_id":null%s}`
	docClient  = `"client_company_name":"Pierwsza Testowa Spółka sp z o.o.","client_first_name":null,"client_last_name":null,"client_street":"Lwowska","client_street_number":"10","client_flat_number":"17","client_city":"Kraków","client_post_code":"31-202","client_tax_code":"2222222222","client_country":"PL","vat_exemption_reason":null`
	docInvoice = `{"id":%d,"uuid":"%s","parent_id":%s,"number":"%s","currency":"PLN","notes":"","kind":"%s","payment_method":"transfer","split_payment":false,"invoice_date":"2026-10-01","sale_date":null,"payment_date":"2026-10-15","net_price":%d,"tax_price":%d,"gross_price":%d,` + docClient + `,"ksef_number":%s,"services":[%s]}`
)

func TestImport(t *testing.T) {
	o, _, _ := setup(t)
	all, _ := o.Companies()
	c := all[0]
	ksef := `null`
	limited, noPrints, noAccount := false, false, true
	owner := invoice.RandomNIP()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-inFakt-ApiKey") != "key" || r.Method != "GET" {
			w.WriteHeader(401)
			fmt.Fprint(w, `{"error":"Klucz API który podałeś jest nieprawidłowy."}`)
			return
		}
		line := fmt.Sprintf(docService, 10000, "")
		lists := map[string][]string{
			"/clients.json": {
				`{"uuid":"c1","company_name":"Pierwsza Testowa Spółka sp z o.o.","street":"Lwowska","street_number":"10","flat_number":"17","city":"Kraków","country":"PL","postal_code":"31-202","nip":"222-22-22-222","email":"a@example.com, b@example.com","first_name":null,"last_name":null}`,
				`{"uuid":"c2","company_name":null,"street":null,"street_number":null,"flat_number":null,"city":"Ateny","country":"EL","postal_code":null,"nip":"EL123456789","email":null,"first_name":"Jan","last_name":"Testowy"}`},
			"/products.json": {`{"uuid":"p1","name":"Macbook Pro","unit":"szt.","tax_symbol":"23","unit_net_price":406423}`},
			"/invoices.json": {
				fmt.Sprintf(docInvoice, 999, "i1", "null", "1/10/2026", "vat", 10000, 2300, 12300, "null", line),
				fmt.Sprintf(docInvoice, 998, "i2", "null", "2/10/2026", "vat", 10000, 2300, 12300, ksef, line),
				fmt.Sprintf(docInvoice, 997, "i3", "null", "1/10/2026", "proforma", 10000, 2300, 12300, "null", line)},
			"/corrective_invoices.json": {fmt.Sprintf(docInvoice, 1004, "k1", "999", "1/KOR/10/2026", "correction", -2000, -460, -2460, "null",
				fmt.Sprintf(docService, 10000, `,"group":1,"correction":false`)+","+fmt.Sprintf(docService, 8000, `,"group":1,"correction":true`))},
		}
		lists["/bank_accounts.json"] = []string{
			`{"id":1,"bank_name":"Drugi","account_number":"PL61109010140000071219812874","swift":"","default":false,"currency":"PLN","custom_name":null}`,
			`{"id":2,"bank_name":"Pierwszy","account_number":"61109010140000071219812874","swift":"WBKPPLPP","default":true,"currency":"PLN","custom_name":null}`,
			`{"id":3,"bank_name":"Trzeci","account_number":"GB82WEST12345698765432","swift":null,"default":false,"currency":"GBP","custom_name":"funty"}`}
		if r.URL.Path == "/account/details.json" {
			if noAccount {
				w.WriteHeader(401)
				return
			}
			fmt.Fprintf(w, `{"company_data":{"first_name":"Jan","last_name":"Testowy","company_name":"Firma Jana","street":"Lwowska 10/17","street_name":"Lwowska","street_number":"10","flat_number":"17","city":"Kraków","postal_code":"31-202","tax_id":"%s","phone_number":"500 000 000"}}`, owner)
			return
		}
		if l, ok := lists[r.URL.Path]; ok {
			if !limited { // the first request has to wait
				limited = true
				w.WriteHeader(429)
				return
			}
			from := 0
			fmt.Sscan(r.URL.Query().Get("offset"), &from)
			fmt.Fprintf(w, `{"metainfo":{"total_count":%d},"entities":[%s]}`, len(l), strings.Join(l[from:min(from+1, len(l))], ",")) // pages of one
			return
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/pdf.json") && noPrints:
			w.WriteHeader(403)
			fmt.Fprint(w, `{"error":"Limit","limit":"cant_print_invoice"}`)
		case strings.HasSuffix(r.URL.Path, "/pdf.json"):
			fmt.Fprint(w, "%PDF "+r.URL.Path)
		default:
			fmt.Fprint(w, "<Faktura/>")
		}
	}))
	defer s.Close()
	api := &infakt.API{Key: "bad", Base: s.URL, Wait: time.Millisecond, Progress: func(string) {}}
	ctx := context.Background()
	if _, err := o.Import(ctx, c, api, false, true); err == nil || !strings.Contains(err.Error(), "nieprawidłowy") {
		t.Error(err)
	}
	api.Key = "key"

	ksef = `"9999999999-20261001-0100001AF629-AF"`
	c.Env = invoice.Prod
	if _, err := o.Import(ctx, c, api, false, true); err == nil || !strings.Contains(err.Error(), "innej firmy") {
		t.Error("another company's account passed:", err)
	}
	if l, _ := o.Clients(); len(l) != 0 {
		t.Error("something was saved from another company's account")
	}

	trial, err := o.AddTestCompany(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := o.Import(ctx, trial, api, false, false); err != nil || got.Clients != 2 || got.Invoices != 3 {
		t.Errorf("a test company can't take an account: %+v %v", got, err)
	}
	if _, err := o.Import(ctx, trial, api, true, false); err == nil || !strings.Contains(err.Error(), "api:account:read") {
		t.Error("a missing permission isn't named:", err)
	}
	noAccount = false
	if got, err := o.Import(ctx, trial, api, true, false); err != nil || got.Company.NIP != trial.NIP || got.Company.Name != "Firma Jana" {
		t.Errorf("%+v %v", got, err)
	}
	if _, err := o.Import(ctx, c, api, true, false); err == nil || !strings.Contains(err.Error(), "innej firmy") {
		t.Error("another company's data passed:", err)
	}
	ksef = `"` + owner + `-20261001-0100001AF629-AF"`
	fresh := &invoice.Company{Env: invoice.Prod, NumberFormat: invoice.DefaultFormat, CorrectionFormat: invoice.DefaultCorrectionFormat, DefaultRate: "8", PaymentDays: 3}
	got, err := o.Import(ctx, fresh, api, true, false)
	if err != nil {
		t.Fatal(err)
	}
	want := invoice.Company{ID: got.Company.ID, Env: invoice.Prod, Name: "Firma Jana", NIP: owner, Address1: "Lwowska 10/17", Address2: "31-202 Kraków", Phone: "500000000",
		Accounts:     []invoice.Account{{Currency: "PLN", Number: "61109010140000071219812874", SWIFT: "WBKPPLPP", Bank: "Pierwszy"}, {Currency: "GBP", Number: "GB82WEST12345698765432", Bank: "Trzeci"}},
		NumberFormat: "{nr}/{mm}/{rrrr}", CorrectionFormat: "{nr}/KOR/{mm}/{rrrr}", DefaultRate: "23", PaymentDays: 14}
	if saved, _ := o.Company(want.ID); want.ID == 0 || !reflect.DeepEqual(*saved, want) || len(got.Skipped) != 1 || got.Invoices != 3 {
		t.Errorf("%+v %+v", saved, got)
	}
	if err := o.RemoveCompany(trial); err != nil {
		t.Error(err)
	}
	p, buyers := must(o.Products())[0], must(o.Clients())
	if !p.For(buyers[0].ID) {
		t.Error("a new product isn't for everybody")
	}
	p.Clients = []int64{buyers[0].ID}
	o.SaveProduct(p)
	if p = must(o.Products())[0]; !p.For(buyers[0].ID) || p.For(buyers[1].ID) {
		t.Error("the product isn't for one client:", p.Clients)
	}
	for _, k := range buyers {
		if err := o.DeleteClient(k.ID); err != nil {
			t.Error(err)
		}
	}
	if p = must(o.Products())[0]; len(p.Clients) != 0 {
		t.Error("the product is still for a deleted client")
	}
	for _, p := range must(o.Products()) {
		o.DeleteProduct(p.ID)
	}

	ksef = `"` + c.NIP + `-20261001-0100001AF629-AF"`
	noPrints = true
	got, err = o.Import(ctx, c, api, false, true)
	if err != nil || got.Clients != 2 || got.Products != 1 || got.Invoices != 3 || got.Last != "2/10/2026" || got.Missing != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	noPrints = false
	if got, err = o.Import(ctx, c, api, false, true); err != nil || got.Clients+got.Products+got.Invoices+got.Missing != 0 {
		t.Fatalf("again: %+v %v", got, err)
	}

	clients, _ := o.Clients()
	if g := clients[0]; g.Name != "Jan Testowy" || g.Country != "GR" || g.IDKind != invoice.IDEU || g.TaxID != "123456789" || g.EUPrefix() != "EL" {
		t.Errorf("%+v", g)
	}
	if p := clients[1]; p.TaxID != "2222222222" || p.Address1 != "Lwowska 10/17" || p.Email != "a@example.com" {
		t.Errorf("%+v", p)
	}
	byNumber := map[string]*invoice.Invoice{}
	list, _ := o.Invoices(c.ID)
	for _, i := range list {
		if i.Status == invoice.Imported {
			byNumber[i.Number], _ = o.Invoice(i.ID)
		}
	}
	first, second, kor := byNumber["1/10/2026"], byNumber["2/10/2026"], byNumber["1/KOR/10/2026"]
	if string(kor.PDF) != "%PDF /corrective_invoices/k1/pdf.json" || kor.Totals().Gross != -2460 || len(kor.Lines) != 1 || string(second.XML) != "<Faktura/>" || len(first.XML) != 0 {
		t.Errorf("%+v", kor)
	}
	if _, err := o.Correct(first); err == nil {
		t.Error("an invoice with a correction in inFakt can be corrected here")
	}
	k, err := o.Correct(second)
	if err != nil || k.Status != invoice.Draft || k.Corrected.KSeFNumber != second.Delivery.KSeFNumber || k.Archive != nil || k.PDF != nil {
		t.Fatal(err, k)
	}
	if k.Lines[0].Price = "90"; k.Totals().Gross != -1230 {
		t.Error(k.Totals())
	}
	c.NumberFormat = "{nr}/{mm}/{rrrr}"
	o.SaveCompany(c)
	o.Now = func() time.Time { return time.Date(2026, 10, 9, 0, 0, 0, 0, time.UTC) }
	if n, _ := o.SuggestNumber(second.Copy()); n != "3/10/2026" {
		t.Error("the numbers don't go on:", n)
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}
