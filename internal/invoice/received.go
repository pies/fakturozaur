package invoice

import "encoding/xml"

// Received is what an FA invoice from someone else says, enough to read it: the seller, the
// lines, and where and when to pay.
type Received struct {
	Seller struct {
		NIP      string `xml:"DaneIdentyfikacyjne>NIP"`
		Name     string `xml:"DaneIdentyfikacyjne>Nazwa"`
		Address1 string `xml:"Adres>AdresL1"`
		Address2 string `xml:"Adres>AdresL2"`
	} `xml:"Podmiot1"`
	Fa struct {
		Currency string `xml:"KodWaluty"`
		Issued   string `xml:"P_1"`
		Number   string `xml:"P_2"`
		Sold     string `xml:"P_6"`
		Gross    string `xml:"P_15"`
		Lines    []struct {
			Name     string `xml:"P_7"`
			Unit     string `xml:"P_8A"`
			Quantity string `xml:"P_8B"`
			Price    string `xml:"P_9A"`
			Net      string `xml:"P_11"`
			Rate     string `xml:"P_12"`
		} `xml:"FaWiersz"`
		Payment struct {
			Due      []string `xml:"TerminPlatnosci>Termin"`
			Paid     string   `xml:"Zaplacono"`
			Accounts []struct {
				Number string `xml:"NrRB"`
				Bank   string `xml:"NazwaBanku"`
			} `xml:"RachunekBankowy"`
		} `xml:"Platnosc"`
	} `xml:"Fa"`
}

// ReadReceived reads an FA invoice. Parts it doesn't know stay empty.
func ReadReceived(data []byte) (*Received, error) {
	var r Received
	return &r, xml.Unmarshal(data, &r)
}
