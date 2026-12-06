// Package store keeps companies, clients, invoices and templates in an SQLite file.
package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	_ "modernc.org/sqlite" // the driver

	"faktury/internal/invoice"
)

const schema = `
CREATE TABLE IF NOT EXISTS companies (id INTEGER PRIMARY KEY AUTOINCREMENT, data TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS clients (id INTEGER PRIMARY KEY AUTOINCREMENT, data TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS templates (id INTEGER PRIMARY KEY AUTOINCREMENT,
	company_id INTEGER NOT NULL REFERENCES companies(id), data TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS invoices (id INTEGER PRIMARY KEY AUTOINCREMENT,
	company_id INTEGER NOT NULL REFERENCES companies(id), status TEXT NOT NULL, number TEXT NOT NULL,
	data TEXT NOT NULL, xml BLOB, upo BLOB, pdf BLOB);
CREATE TABLE IF NOT EXISTS products (id INTEGER PRIMARY KEY AUTOINCREMENT, data TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS settings (name TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS received (company_id INTEGER NOT NULL, ksef_number TEXT NOT NULL,
	data TEXT NOT NULL, xml BLOB, PRIMARY KEY (company_id, ksef_number));
CREATE TABLE IF NOT EXISTS received_paid (company_id INTEGER NOT NULL, ksef_number TEXT NOT NULL,
	paid TEXT NOT NULL, PRIMARY KEY (company_id, ksef_number));
CREATE UNIQUE INDEX IF NOT EXISTS invoice_numbers ON invoices (company_id, number) WHERE number <> '' AND status <> 'imported';
`

// Store is the database.
type Store struct {
	db      *sql.DB
	history history
}

// Open opens the file, or makes it.
func Open(file string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(file, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	f.Close()
	db, err := sql.Open("sqlite", "file:"+file+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=synchronous(2)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		return nil, fmt.Errorf("baza %s: %w", file, err)
	}
	s := &Store{db: db}
	return s, s.watch()
}

// Close closes the file.
func (s *Store) Close() error { return s.db.Close() }

func list[T any](s *Store, query string, scan func(*sql.Rows) (*T, error), args ...any) ([]*T, error) {
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*T
	for rows.Next() {
		x, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// put inserts a row with the id 0, or updates it.
func (s *Store) put(table string, id *int64, v any, company int64) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if *id != 0 {
		_, err = s.db.Exec("UPDATE "+table+" SET data=? WHERE id=?", string(data), *id)
		return err
	}
	var r sql.Result
	if company != 0 {
		r, err = s.db.Exec("INSERT INTO "+table+" (company_id, data) VALUES (?,?)", company, string(data))
	} else {
		r, err = s.db.Exec("INSERT INTO "+table+" (data) VALUES (?)", string(data))
	}
	if err != nil {
		return err
	}
	*id, err = r.LastInsertId()
	return err
}

// Companies are all companies, the oldest first.
func (s *Store) Companies() ([]*invoice.Company, error) {
	return list(s, "SELECT id, data FROM companies ORDER BY id", func(r *sql.Rows) (*invoice.Company, error) {
		var c invoice.Company
		var id int64
		var data string
		if err := r.Scan(&id, &data); err != nil {
			return nil, err
		}
		err := json.Unmarshal([]byte(data), &c)
		c.ID = id
		return &c, err
	})
}

// Company is the company with this id.
func (s *Store) Company(id int64) (*invoice.Company, error) {
	all, err := s.Companies()
	if err != nil {
		return nil, err
	}
	for _, c := range all {
		if c.ID == id {
			return c, nil
		}
	}
	return nil, errors.New("nie ma takiej firmy")
}

// SaveCompany adds or changes a company.
func (s *Store) SaveCompany(c *invoice.Company) error {
	all, err := s.Companies()
	if err != nil {
		return err
	}
	for _, o := range all {
		if o.ID != c.ID && o.NIP == c.NIP && o.Env == c.Env {
			return fmt.Errorf("firma z NIP-em %s już jest: %s", c.NIP, o.Name)
		}
	}
	return s.put("companies", &c.ID, c, 0)
}

// DeleteCompany deletes a company with its drafts and templates. A real company's invoices
// have to be kept, so with them it stays.
func (s *Store) DeleteCompany(c *invoice.Company) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if c.Env != invoice.Test {
		var n int
		if err := tx.QueryRow("SELECT COUNT(*) FROM invoices WHERE company_id=? AND status<>?", c.ID, invoice.Draft).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return errors.New("ta firma ma faktury wysłane do KSeF, a te trzeba przechowywać")
		}
	}
	for _, q := range []string{"DELETE FROM invoices WHERE company_id=?", "DELETE FROM templates WHERE company_id=?", "DELETE FROM companies WHERE id=?"} {
		if _, err := tx.Exec(q, c.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Clients are all clients by name, shared by the companies.
func (s *Store) Clients() ([]*invoice.Client, error) {
	return list(s, "SELECT id, data FROM clients ORDER BY lower(json_extract(data,'$.name'))", func(r *sql.Rows) (*invoice.Client, error) {
		var c invoice.Client
		var id int64
		var data string
		if err := r.Scan(&id, &data); err != nil {
			return nil, err
		}
		err := json.Unmarshal([]byte(data), &c)
		c.ID = id
		return &c, err
	})
}

// SaveClient adds or changes a client. Invoices have copies of their own.
func (s *Store) SaveClient(c *invoice.Client) error { return s.put("clients", &c.ID, c, 0) }

// DeleteClient deletes a client. Products that were only for this one stay, for everybody.
func (s *Store) DeleteClient(id int64) error {
	products, err := s.Products()
	if err != nil {
		return err
	}
	for _, p := range products {
		if i := slices.Index(p.Clients, id); i >= 0 {
			p.Clients = slices.Delete(p.Clients, i, i+1)
			if err := s.SaveProduct(p); err != nil {
				return err
			}
		}
	}
	_, err = s.db.Exec("DELETE FROM clients WHERE id=?", id)
	return err
}

// Products are all products by name, shared by the companies.
func (s *Store) Products() ([]*invoice.Product, error) {
	return list(s, "SELECT id, data FROM products ORDER BY lower(json_extract(data,'$.name'))", func(r *sql.Rows) (*invoice.Product, error) {
		var p invoice.Product
		var id int64
		var data string
		if err := r.Scan(&id, &data); err != nil {
			return nil, err
		}
		err := json.Unmarshal([]byte(data), &p)
		p.ID = id
		return &p, err
	})
}

// SaveProduct adds or changes a product.
func (s *Store) SaveProduct(p *invoice.Product) error { return s.put("products", &p.ID, p, 0) }

// DeleteProduct deletes a product.
func (s *Store) DeleteProduct(id int64) error {
	_, err := s.db.Exec("DELETE FROM products WHERE id=?", id)
	return err
}

// SaveImported adds an invoice that was issued elsewhere, or changes it.
func (s *Store) SaveImported(i *invoice.Invoice) error {
	i.Status = invoice.Imported
	data, err := json.Marshal(i)
	if err != nil {
		return err
	}
	if i.ID != 0 {
		return changed(s.db.Exec("UPDATE invoices SET data=?, number=? WHERE id=? AND status='imported'", string(data), i.Number, i.ID))
	}
	r, err := s.db.Exec("INSERT INTO invoices (company_id, status, number, data) VALUES (?,?,?,?)", i.CompanyID, i.Status, i.Number, string(data))
	if err != nil {
		return err
	}
	i.ID, err = r.LastInsertId()
	return err
}

// SaveFiles adds the original files of an imported invoice.
func (s *Store) SaveFiles(id int64, pdf, xml []byte) error {
	return changed(s.db.Exec("UPDATE invoices SET pdf=COALESCE(?,pdf), xml=COALESCE(?,xml) WHERE id=? AND status='imported'", pdf, xml, id))
}

// Files says which original files of an imported invoice are here.
func (s *Store) Files(id int64) (pdf, xml bool, err error) {
	err = s.db.QueryRow("SELECT pdf IS NOT NULL, xml IS NOT NULL FROM invoices WHERE id=?", id).Scan(&pdf, &xml)
	return pdf, xml, err
}

// Templates are a company's templates, or everyone's for 0.
func (s *Store) Templates(company int64) ([]*invoice.Template, error) {
	return list(s, "SELECT id, company_id, data FROM templates WHERE ?1=0 OR company_id=?1 ORDER BY lower(json_extract(data,'$.name'))",
		func(r *sql.Rows) (*invoice.Template, error) {
			var t invoice.Template
			var id, company int64
			var data string
			if err := r.Scan(&id, &company, &data); err != nil {
				return nil, err
			}
			err := json.Unmarshal([]byte(data), &t)
			t.ID, t.CompanyID = id, company
			return &t, err
		}, company)
}

// SaveTemplate adds or changes a template.
func (s *Store) SaveTemplate(t *invoice.Template) error {
	return s.put("templates", &t.ID, t, t.CompanyID)
}

// DeleteTemplate deletes a template.
func (s *Store) DeleteTemplate(id int64) error {
	_, err := s.db.Exec("DELETE FROM templates WHERE id=?", id)
	return err
}

// The files are only read for a single invoice.
const (
	listColumns    = "SELECT id, company_id, status, number, data, NULL, NULL, NULL FROM invoices "
	invoiceColumns = "SELECT id, company_id, status, number, data, xml, upo, pdf FROM invoices "
)

func scanInvoice(r *sql.Rows) (*invoice.Invoice, error) {
	var i invoice.Invoice
	var data string
	var id, company int64
	var status invoice.Status
	var number string
	var xml, upo, pdf []byte
	if err := r.Scan(&id, &company, &status, &number, &data, &xml, &upo, &pdf); err != nil {
		return nil, err
	}
	err := json.Unmarshal([]byte(data), &i)
	i.ID, i.CompanyID, i.Status, i.Number, i.XML, i.UPO, i.PDF = id, company, status, number, xml, upo, pdf
	return &i, err
}

// Invoices are a company's invoices without their files: drafts first, then the newest.
func (s *Store) Invoices(company int64) ([]*invoice.Invoice, error) {
	return list(s, listColumns+`WHERE company_id=? ORDER BY status<>'draft', json_extract(data,'$.issueDate') DESC, id DESC`, scanInvoice, company)
}

// Unfinished are the invoices of all companies whose fate in KSeF isn't known.
func (s *Store) Unfinished() ([]*invoice.Invoice, error) {
	return list(s, listColumns+`WHERE status=?`, scanInvoice, invoice.Sending)
}

// Invoice is the invoice with this id.
func (s *Store) Invoice(id int64) (*invoice.Invoice, error) {
	l, err := list(s, invoiceColumns+`WHERE id=?`, scanInvoice, id)
	if err != nil {
		return nil, err
	}
	if len(l) == 0 {
		return nil, errors.New("nie ma takiej faktury")
	}
	return l[0], nil
}

// ErrNotDraft is for a change to an invoice that was sent meanwhile.
var ErrNotDraft = errors.New("ta faktura nie jest już szkicem")

// SaveDraft adds or changes a draft. It never touches an invoice that was sent.
func (s *Store) SaveDraft(i *invoice.Invoice) error {
	i.Status, i.Number = invoice.Draft, ""
	data, err := json.Marshal(i)
	if err != nil {
		return err
	}
	if i.ID == 0 {
		r, err := s.db.Exec("INSERT INTO invoices (company_id, status, number, data) VALUES (?,?,'',?)", i.CompanyID, i.Status, string(data))
		if err != nil {
			return err
		}
		i.ID, err = r.LastInsertId()
		return err
	}
	return changed(s.db.Exec("UPDATE invoices SET data=? WHERE id=? AND status='draft'", string(data), i.ID))
}

// Advance saves an invoice on its way through KSeF, if it still has the status from.
func (s *Store) Advance(i *invoice.Invoice, from invoice.Status) error {
	data, err := json.Marshal(i)
	if err != nil {
		return err
	}
	return changed(s.db.Exec("UPDATE invoices SET status=?, number=?, data=?, xml=?, upo=? WHERE id=? AND status=?",
		i.Status, i.Number, string(data), i.XML, i.UPO, i.ID, from))
}

// SaveUPO adds the receipt to an accepted invoice.
func (s *Store) SaveUPO(id int64, upo []byte) error {
	_, err := s.db.Exec("UPDATE invoices SET upo=? WHERE id=?", upo, id)
	return err
}

func changed(r sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, err := r.RowsAffected(); err != nil || n == 1 {
		return err
	}
	return ErrNotDraft
}

// DeleteDraft deletes a draft.
func (s *Store) DeleteDraft(id int64) error {
	return changed(s.db.Exec("DELETE FROM invoices WHERE id=? AND status='draft'", id))
}

// Setting is a setting of the app, or "".
func (s *Store) Setting(name string) (string, error) {
	var v string
	err := s.db.QueryRow("SELECT value FROM settings WHERE name=?", name).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return v, err
}

// SaveSetting changes a setting of the app.
func (s *Store) SaveSetting(name, value string) error {
	_, err := s.db.Exec("INSERT INTO settings VALUES (?1,?2) ON CONFLICT (name) DO UPDATE SET value=?2", name, value)
	return err
}

// Kinds of things that can go to the archive.
const (
	Companies = "companies"
	Clients   = "clients"
	Products  = "products"
	Templates = "templates"
	Invoices  = "invoices"
)

// Hide puts a thing in the archive, or takes it back. Nothing else of it changes, also of an
// invoice that was sent.
func (s *Store) Hide(kind string, id int64, hidden bool) error {
	if !slices.Contains(tables, kind) {
		return fmt.Errorf("no table %s", kind)
	}
	q := "json_remove(data,'$.hidden')"
	if hidden {
		q = "json_set(data,'$.hidden',json('true'))"
	}
	_, err := s.db.Exec("UPDATE "+kind+" SET data="+q+" WHERE id=?", id)
	return err
}

// Unsaved are the copies of what is being edited and not saved yet, by their keys. They are
// apart from what they edit, so that they come back after a crash.
func (s *Store) Unsaved() (map[string]string, error) {
	rows, err := s.db.Query("SELECT name, value FROM settings WHERE name LIKE 'unsaved:%'")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	all := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		all[strings.TrimPrefix(k, "unsaved:")] = v
	}
	return all, rows.Err()
}

// KeepUnsaved keeps a copy of what is being edited. An empty one goes away.
func (s *Store) KeepUnsaved(key, value string) error {
	if value == "" {
		_, err := s.db.Exec("DELETE FROM settings WHERE name=?", "unsaved:"+key)
		return err
	}
	return s.SaveSetting("unsaved:"+key, value)
}

// SaveReceived keeps what KSeF says about an invoice a company got, by its KSeF number.
func (s *Store) SaveReceived(company int64, ksefNumber string, data []byte) error {
	_, err := s.db.Exec("INSERT INTO received (company_id, ksef_number, data) VALUES (?1,?2,?3) ON CONFLICT DO UPDATE SET data=?3",
		company, ksefNumber, string(data))
	return err
}

// Received are the kept invoices that a company got.
func (s *Store) Received(company int64) ([][]byte, error) {
	rows, err := s.db.Query("SELECT data FROM received WHERE company_id=?", company)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var all [][]byte
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			return nil, err
		}
		all = append(all, []byte(d))
	}
	return all, rows.Err()
}

// ReceivedXML is the kept XML of an invoice a company got, or nil.
func (s *Store) ReceivedXML(company int64, ksefNumber string) ([]byte, error) {
	var x []byte
	err := s.db.QueryRow("SELECT xml FROM received WHERE company_id=? AND ksef_number=?", company, ksefNumber).Scan(&x)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return x, err
}

// SaveReceivedXML keeps the XML of an invoice a company got.
func (s *Store) SaveReceivedXML(company int64, ksefNumber string, xml []byte) error {
	_, err := s.db.Exec("UPDATE received SET xml=? WHERE company_id=? AND ksef_number=?", xml, company, ksefNumber)
	return err
}

// ReceivedPaid are the days on which the received invoices of a company were marked paid.
func (s *Store) ReceivedPaid(company int64) (map[string]string, error) {
	rows, err := s.db.Query("SELECT ksef_number, paid FROM received_paid WHERE company_id=?", company)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	all := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		all[k] = v
	}
	return all, rows.Err()
}

// SetReceivedPaid marks a received invoice paid on a day, or not paid with "".
func (s *Store) SetReceivedPaid(company int64, ksefNumber, day string) error {
	if day == "" {
		_, err := s.db.Exec("DELETE FROM received_paid WHERE company_id=? AND ksef_number=?", company, ksefNumber)
		return err
	}
	_, err := s.db.Exec("INSERT INTO received_paid VALUES (?1,?2,?3) ON CONFLICT DO UPDATE SET paid=?3", company, ksefNumber, day)
	return err
}

// ReceivedWithoutXML are the KSeF numbers of a company's received invoices whose XML is not kept.
func (s *Store) ReceivedWithoutXML(company int64) ([]string, error) {
	rows, err := s.db.Query("SELECT ksef_number FROM received WHERE company_id=? AND xml IS NULL", company)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var all []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		all = append(all, k)
	}
	return all, rows.Err()
}
