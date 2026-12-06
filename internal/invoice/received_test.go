package invoice

import "testing"

func TestReadReceived(t *testing.T) {
	inv := draft(polish(), "PLN", Line{Name: "Usługa", Quantity: "2", Unit: "godz.", Price: "100", Rate: "23"})
	r, err := ReadReceived([]byte(issue(t, inv, "FV/1/12/2026"))) // what we send is also what others send
	if err != nil {
		t.Fatal(err)
	}
	if r.Fa.Number != "FV/1/12/2026" || r.Seller.NIP != "5265877635" || len(r.Fa.Lines) != 1 || r.Fa.Lines[0].Name != "Usługa" || r.Fa.Lines[0].Net != "200.00" {
		t.Errorf("%+v", r)
	}
	if len(r.Fa.Payment.Accounts) == 0 || r.Fa.Gross != "246.00" || len(r.Fa.Payment.Due) == 0 {
		t.Errorf("payment %+v, gross %q", r.Fa.Payment, r.Fa.Gross)
	}
}
