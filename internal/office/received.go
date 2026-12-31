package office

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"faktury/internal/invoice"
	"faktury/internal/ksef"
)

// ksefStart is when KSeF 2.0 began to keep invoices.
var ksefStart = time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)

// Got is an invoice a company got: what KSeF told about it, and what its XML and the user add.
type Got struct {
	*ksef.Received
	Due  string // the payment day, from the XML; "" if it is not read yet, or has none
	Paid string // the day it was marked paid, or "invoice" if the invoice itself says it is
}

// Received are the invoices a company got, as KSeF told about them last time, the newest first.
func (o *Office) Received(company int64) ([]*Got, error) {
	rows, err := o.Store.Received(company)
	if err != nil {
		return nil, err
	}
	paid, err := o.Store.ReceivedPaid(company)
	if err != nil {
		return nil, err
	}
	var all []*Got
	for _, d := range rows {
		var r ksef.Received
		if err := json.Unmarshal(d, &r); err != nil {
			return nil, err
		}
		g := &Got{Received: &r, Paid: paid[r.KSeFNumber]}
		if x, _ := o.Store.ReceivedXML(company, r.KSeFNumber); x != nil {
			if inv, err := invoice.ReadReceived(x); err == nil {
				if len(inv.Fa.Payment.Due) > 0 {
					g.Due = inv.Fa.Payment.Due[0]
				}
				if inv.Fa.Payment.Paid == "1" && g.Paid == "" {
					g.Paid = "invoice"
				}
			}
		}
		all = append(all, g)
	}
	slices.SortFunc(all, func(a, b *Got) int {
		if c := strings.Compare(b.IssueDate, a.IssueDate); c != 0 {
			return c
		}
		return strings.Compare(b.Stored, a.Stored)
	})
	return all, nil
}

// FetchReceived asks KSeF for the invoices that the company got since it asked last, and keeps
// them. It returns how many are new.
func (o *Office) FetchReceived(ctx context.Context, c *invoice.Company) (int, error) {
	g, err := o.gateway(c)
	if err != nil {
		return 0, err
	}
	mark := "received-" + strconv.FormatInt(c.ID, 10) // when the last one was stored in KSeF
	now := o.Now().UTC()
	since := ksefStart
	if c.Env == invoice.Test {
		since = now.AddDate(0, 0, -90)
	}
	if v, _ := o.Setting(mark); v != "" {
		if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
			since = t.Add(-time.Minute) // the ones of the same moment come again, and are kept once
		}
	}
	got, err := g.Received(ctx, since, now)
	if err == nil || len(got) == 0 {
		o.note(c, err)
	}
	old, _ := o.Store.Received(c.ID)
	known := map[string]bool{}
	for _, d := range old {
		var r ksef.Received
		if json.Unmarshal(d, &r) == nil {
			known[r.KSeFNumber] = true
		}
	}
	added, last := 0, ""
	for _, r := range got {
		d, _ := json.Marshal(r)
		if e := o.SaveReceived(c.ID, r.KSeFNumber, d); e != nil {
			return added, e
		}
		if !known[r.KSeFNumber] {
			added++
		}
		last = max(last, r.Stored)
	}
	if last != "" { // so far it is all there, also when a later span failed
		if e := o.SaveSetting(mark, last); e != nil {
			err = errors.Join(err, e)
		}
	}
	return added, err
}

// ReceivedXML is a received invoice as it is in KSeF, kept after the first time.
func (o *Office) ReceivedXML(ctx context.Context, c *invoice.Company, ksefNumber string) ([]byte, error) {
	if x, err := o.Store.ReceivedXML(c.ID, ksefNumber); err != nil || x != nil {
		return x, err
	}
	g, err := o.gateway(c)
	if err != nil {
		return nil, err
	}
	x, err := g.InvoiceXML(ctx, ksefNumber)
	o.note(c, err)
	if err != nil {
		return nil, err
	}
	return x, o.SaveReceivedXML(c.ID, ksefNumber, x)
}

// MarkPaid marks a received invoice paid today, or not paid.
func (o *Office) MarkPaid(company int64, ksefNumber string, paid bool) error {
	day := ""
	if paid {
		day = o.Now().Format(time.DateOnly)
	}
	return o.SetReceivedPaid(company, ksefNumber, day)
}

// FetchReceivedXML gets the XML of the received invoices that don't have it yet, for their
// payment days. It returns how many it got.
func (o *Office) FetchReceivedXML(ctx context.Context, c *invoice.Company) (int, error) {
	missing, err := o.ReceivedWithoutXML(c.ID)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, k := range missing {
		if _, err := o.ReceivedXML(ctx, c, k); err != nil {
			var answer *ksef.Error
			if errors.As(err, &answer) && !errors.Is(err, ksef.ErrLogin) {
				continue // KSeF has it a moment after it took it: next time
			}
			return n, err
		}
		n++
	}
	return n, nil
}
