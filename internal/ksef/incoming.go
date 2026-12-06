package ksef

import (
	"context"
	"net/url"
	"strconv"
	"time"
)

// Received is what KSeF tells about an invoice that a company got: one where it is the buyer.
type Received struct {
	KSeFNumber string  `json:"ksefNumber"`
	Number     string  `json:"invoiceNumber"`
	IssueDate  string  `json:"issueDate"`
	Stored     string  `json:"permanentStorageDate"`
	Net        float64 `json:"netAmount"`
	Gross      float64 `json:"grossAmount"`
	VAT        float64 `json:"vatAmount"` // in PLN
	Currency   string  `json:"currency"`
	Type       string  `json:"invoiceType"` // Vat, Kor, Zal...
	Seller     struct {
		NIP  string `json:"nip"`
		Name string `json:"name"`
	} `json:"seller"`
	HasAttachment bool `json:"hasAttachment"`
}

// window is the longest span that KSeF searches at once.
const window = 90 * 24 * time.Hour

// Received lists the invoices that the company got, stored in KSeF from since until now, the
// oldest first. It needs the permission to view invoices.
func (c *Client) Received(ctx context.Context, since, now time.Time) ([]Received, error) {
	var all []Received
	from := since.UTC()
	for from.Before(now) {
		to := from.Add(window)
		if to.After(now) {
			to = now
		}
		next, err := c.received(ctx, from, to)
		if err != nil {
			return all, err
		}
		all = append(all, next...)
		from = to
	}
	return all, nil
}

// received lists one span, page by page.
func (c *Client) received(ctx context.Context, from, to time.Time) ([]Received, error) {
	var all []Received
	for offset := 0; ; {
		var page struct {
			HasMore     bool       `json:"hasMore"`
			IsTruncated bool       `json:"isTruncated"`
			Invoices    []Received `json:"invoices"`
		}
		filters := map[string]any{
			"subjectType": "Subject2",
			"dateRange": map[string]any{
				"dateType": "PermanentStorage",
				"from":     from.Format(time.RFC3339),
				"to":       to.Format(time.RFC3339),
			},
		}
		q := url.Values{"sortOrder": {"Asc"}, "pageSize": {"250"}, "pageOffset": {strconv.Itoa(offset)}}
		if err := c.authed(ctx, "POST", "/invoices/query/metadata?"+q.Encode(), filters, &page); err != nil {
			return all, err
		}
		all = append(all, page.Invoices...)
		switch {
		case !page.HasMore || len(page.Invoices) == 0:
			return all, nil
		case page.IsTruncated: // go on from the last one
			last, err := time.Parse(time.RFC3339, page.Invoices[len(page.Invoices)-1].Stored)
			if err != nil || !last.After(from) {
				return all, err
			}
			from, offset = last, 0
		default:
			offset++
		}
	}
}

// InvoiceXML is an invoice as it is in KSeF.
func (c *Client) InvoiceXML(ctx context.Context, ksefNumber string) ([]byte, error) {
	var xml []byte
	err := c.authed(ctx, "GET", "/invoices/ksef/"+url.PathEscape(ksefNumber), nil, &xml)
	return xml, err
}
