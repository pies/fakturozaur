// Package ksef talks to KSeF 2.0: it logs in, sends invoices and reads their status.
package ksef

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"faktury/internal/invoice"
)

// Hosts of the environments.
var apiHost = map[invoice.Env]string{
	invoice.Test: "https://api-test.ksef.mf.gov.pl/v2",
	invoice.Prod: "https://api.ksef.mf.gov.pl/v2",
}

var qrHost = map[invoice.Env]string{
	invoice.Test: "https://qr-test.ksef.mf.gov.pl",
	invoice.Prod: "https://qr.ksef.mf.gov.pl",
}

// Link is the address for the QR code, where anyone can check the invoice (KOD I).
func Link(env invoice.Env, nip, issueDate string, xml []byte) string {
	if d, err := time.Parse(time.DateOnly, issueDate); err == nil {
		issueDate = d.Format("02-01-2006")
	}
	h := sha256.Sum256(xml)
	return fmt.Sprintf("%s/invoice/%s/%s/%s", qrHost[env], nip, issueDate, base64.RawURLEncoding.EncodeToString(h[:]))
}

// Hash is how KSeF identifies the content of an invoice.
func Hash(xml []byte) string {
	h := sha256.Sum256(xml)
	return b64(h[:])
}

// Client is one company's connection.
type Client struct {
	base  string
	nip   string
	creds *Credentials
	http  *http.Client
	poll  time.Duration

	mu      sync.Mutex
	access  secret
	refresh secret
}

type secret struct {
	Token      string    `json:"token"`
	ValidUntil time.Time `json:"validUntil"`
}

func (s secret) valid() bool { return s.Token != "" && time.Until(s.ValidUntil) > time.Minute }

// New is a client for a company. It logs in when it needs to.
func New(env invoice.Env, nip string, creds *Credentials) *Client {
	return &Client{base: apiHost[env], nip: nip, creds: creds, http: &http.Client{Timeout: 60 * time.Second}, poll: time.Second}
}

// Error is an answer of KSeF that refuses something.
type Error struct {
	HTTP int
	Text string
}

func (e *Error) Error() string { return "KSeF: " + e.Text }

func readError(code int, body []byte) error {
	var p struct {
		Title, Detail string
		ReasonCode    string
		Errors        []struct {
			Code        int
			Description string
			Details     []string
		}
	}
	json.Unmarshal(body, &p)
	var parts []string
	for _, e := range p.Errors {
		s := e.Description
		if len(e.Details) > 0 {
			s += " (" + strings.Join(e.Details, "; ") + ")"
		}
		parts = append(parts, s)
	}
	if len(parts) == 0 {
		for _, s := range []string{p.Detail, p.Title} {
			if s != "" {
				parts = append(parts, s)
				break
			}
		}
	}
	if len(parts) == 0 {
		parts = append(parts, "błąd HTTP "+strconv.Itoa(code))
	}
	return &Error{code, strings.Join(parts, "; ")}
}

// call makes a request. The body is JSON, or XML if it is []byte; so is the answer.
func (c *Client) call(ctx context.Context, method, path, token string, body, answer any) error {
	var data []byte
	kind := "application/json"
	switch b := body.(type) {
	case nil:
	case []byte:
		data, kind = b, "application/xml"
	default:
		var err error
		if data, err = json.Marshal(b); err != nil {
			return err
		}
	}
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, method, c.base+path, bytes.NewReader(data))
		if err != nil {
			return err
		}
		if body != nil {
			req.Header.Set("Content-Type", kind)
		}
		req.Header.Set("X-Error-Format", "problem-details")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := c.http.Do(req)
		if err != nil {
			return fmt.Errorf("brak połączenia z KSeF: %w", err)
		}
		got, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
		resp.Body.Close()
		if err != nil {
			return fmt.Errorf("przerwane połączenie z KSeF: %w", err)
		}
		if resp.StatusCode == http.StatusTooManyRequests && attempt < 2 {
			// KSeF didn't take this request, so it is safe to repeat.
			wait, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
			if wait = max(wait, 1); wait <= 60 {
				if err := sleep(ctx, time.Duration(wait)*time.Second); err != nil {
					return err
				}
				continue
			}
		}
		if resp.StatusCode >= 300 {
			return readError(resp.StatusCode, got)
		}
		switch a := answer.(type) {
		case nil:
			return nil
		case *[]byte:
			*a = got
			return nil
		}
		if err := json.Unmarshal(got, answer); err != nil {
			return fmt.Errorf("niezrozumiała odpowiedź KSeF: %w", err)
		}
		return nil
	}
}

func sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

type status struct {
	Code        int      `json:"code"`
	Description string   `json:"description"`
	Details     []string `json:"details"`
}

func (s status) String() string {
	if len(s.Details) > 0 {
		return s.Description + ": " + strings.Join(s.Details, "; ")
	}
	return s.Description
}

// publicKey is the ministry's newest valid key for a use.
func (c *Client) publicKey(ctx context.Context, use string) (*rsa.PublicKey, string, error) {
	var list []struct {
		Certificate []byte    `json:"certificate"`
		PublicKeyID string    `json:"publicKeyId"`
		ValidFrom   time.Time `json:"validFrom"`
		ValidTo     time.Time `json:"validTo"`
		Usage       []string  `json:"usage"`
	}
	if err := c.call(ctx, "GET", "/security/public-key-certificates", "", nil, &list); err != nil {
		return nil, "", err
	}
	best, now := -1, time.Now()
	for i, k := range list {
		if slices.Contains(k.Usage, use) && now.After(k.ValidFrom) && now.Before(k.ValidTo) && (best < 0 || k.ValidFrom.After(list[best].ValidFrom)) {
			best = i
		}
	}
	if best < 0 {
		return nil, "", errors.New("KSeF nie podaje ważnego klucza do szyfrowania")
	}
	cert, err := x509.ParseCertificate(list[best].Certificate)
	if err != nil {
		return nil, "", fmt.Errorf("klucz KSeF: %w", err)
	}
	key, ok := cert.PublicKey.(*rsa.PublicKey)
	if !ok {
		return nil, "", errors.New("klucz KSeF nie jest kluczem RSA")
	}
	return key, list[best].PublicKeyID, nil
}

func seal(key *rsa.PublicKey, data []byte) (string, error) {
	b, err := rsa.EncryptOAEP(sha256.New(), rand.Reader, key, data, nil)
	return b64(b), err
}

// Login checks the credentials and gets access. Other calls do it when needed.
func (c *Client) Login(ctx context.Context) error {
	_, err := c.token(ctx)
	return err
}

// ErrLogin is in the errors of a login that KSeF refused.
var ErrLogin = errors.New("KSeF nie przyjął logowania")

func (c *Client) token(ctx context.Context) (token string, err error) {
	defer func() {
		var e *Error
		if errors.As(err, &e) {
			err = fmt.Errorf("%w: %w", ErrLogin, err)
		}
	}()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.access.valid() {
		return c.access.Token, nil
	}
	if c.refresh.valid() {
		var a struct {
			AccessToken secret `json:"accessToken"`
		}
		if c.call(ctx, "POST", "/auth/token/refresh", c.refresh.Token, nil, &a) == nil {
			c.access = a.AccessToken
			return c.access.Token, nil
		}
	}

	var ch struct {
		Challenge   string `json:"challenge"`
		TimestampMs int64  `json:"timestampMs"`
	}
	if err := c.call(ctx, "POST", "/auth/challenge", "", nil, &ch); err != nil {
		return "", err
	}
	var started struct {
		ReferenceNumber     string `json:"referenceNumber"`
		AuthenticationToken secret `json:"authenticationToken"`
	}
	if c.creds.Token != "" {
		key, id, err := c.publicKey(ctx, "KsefTokenEncryption")
		if err != nil {
			return "", err
		}
		sealed, err := seal(key, fmt.Appendf(nil, "%s|%d", c.creds.Token, ch.TimestampMs))
		if err != nil {
			return "", err
		}
		err = c.call(ctx, "POST", "/auth/ksef-token", "", map[string]any{
			"challenge":         ch.Challenge,
			"contextIdentifier": map[string]string{"type": "Nip", "value": c.nip},
			"encryptedToken":    sealed,
			"publicKeyId":       id,
		}, &started)
		if err != nil {
			return "", err
		}
	} else {
		cert, key, err := c.creds.pair()
		if err != nil {
			return "", err
		}
		// A minute back, in case this computer's clock is ahead.
		doc, err := authRequest(ch.Challenge, c.nip, cert, key, time.Now().Add(-time.Minute))
		if err != nil {
			return "", err
		}
		if err := c.call(ctx, "POST", "/auth/xades-signature", "", doc, &started); err != nil {
			return "", err
		}
	}

	path := "/auth/rev2/" + url.PathEscape(started.ReferenceNumber)
	for {
		var a struct {
			Status status `json:"status"`
		}
		err := c.call(ctx, "GET", path, started.AuthenticationToken.Token, nil, &a)
		var e *Error
		if errors.As(err, &e) && e.HTTP == http.StatusNotFound && strings.Contains(path, "/rev2/") {
			path = strings.Replace(path, "/rev2/", "/", 1) // an environment that doesn't have it yet
			continue
		}
		if err != nil {
			return "", err
		}
		if a.Status.Code == 200 {
			break
		}
		if a.Status.Code >= 300 {
			return "", &Error{0, a.Status.String()}
		}
		if err := sleep(ctx, c.poll); err != nil {
			return "", fmt.Errorf("KSeF nie potwierdził logowania: %w", err)
		}
	}
	var t struct {
		AccessToken  secret `json:"accessToken"`
		RefreshToken secret `json:"refreshToken"`
	}
	if err := c.call(ctx, "POST", "/auth/token/redeem", started.AuthenticationToken.Token, nil, &t); err != nil {
		return "", err
	}
	c.access, c.refresh = t.AccessToken, t.RefreshToken
	return c.access.Token, nil
}

func (c *Client) authed(ctx context.Context, method, path string, body, answer any) error {
	token, err := c.token(ctx)
	if err != nil {
		return err
	}
	return c.call(ctx, method, path, token, body, answer)
}

// Session is an open session for sending, with its own key.
type Session struct {
	Reference string
	c         *Client
	key, iv   []byte
}

// Open starts a session for FA(3) invoices.
func (c *Client) Open(ctx context.Context) (*Session, error) {
	pub, id, err := c.publicKey(ctx, "SymmetricKeyEncryption")
	if err != nil {
		return nil, err
	}
	s := &Session{c: c, key: make([]byte, 32), iv: make([]byte, 16)}
	rand.Read(s.key)
	rand.Read(s.iv)
	sealed, err := seal(pub, s.key)
	if err != nil {
		return nil, err
	}
	var a struct {
		ReferenceNumber string `json:"referenceNumber"`
	}
	err = c.authed(ctx, "POST", "/sessions/online", map[string]any{
		"formCode":   map[string]string{"systemCode": "FA (3)", "schemaVersion": "1-0E", "value": "FA"},
		"encryption": map[string]string{"encryptedSymmetricKey": sealed, "initializationVector": b64(s.iv), "publicKeyId": id},
	}, &a)
	s.Reference = a.ReferenceNumber
	return s, err
}

func encrypt(key, iv, data []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	pad := aes.BlockSize - len(data)%aes.BlockSize
	out := append(slices.Clone(data), bytes.Repeat([]byte{byte(pad)}, pad)...)
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(out, out)
	return out, nil
}

// Send sends an invoice and returns its reference number. After an error it may still
// have arrived: Find tells.
func (s *Session) Send(ctx context.Context, xml []byte) (string, error) {
	sealed, err := encrypt(s.key, s.iv, xml)
	if err != nil {
		return "", err
	}
	var a struct {
		ReferenceNumber string `json:"referenceNumber"`
	}
	err = s.c.authed(ctx, "POST", "/sessions/online/"+url.PathEscape(s.Reference)+"/invoices", map[string]any{
		"invoiceHash": Hash(xml), "invoiceSize": len(xml),
		"encryptedInvoiceHash": Hash(sealed), "encryptedInvoiceSize": len(sealed),
		"encryptedInvoiceContent": b64(sealed), "offlineMode": false,
	}, &a)
	return a.ReferenceNumber, err
}

// Close ends a session: nothing more can arrive in it.
func (c *Client) Close(ctx context.Context, session string) error {
	return c.authed(ctx, "POST", "/sessions/online/"+url.PathEscape(session)+"/close", nil, nil)
}

// Find looks in a session for an invoice with this content. It returns an empty string if
// it isn't there.
func (c *Client) Find(ctx context.Context, session string, xml []byte) (string, error) {
	var a struct {
		Invoices []struct {
			ReferenceNumber string `json:"referenceNumber"`
			InvoiceHash     string `json:"invoiceHash"`
		} `json:"invoices"`
	}
	if err := c.authed(ctx, "GET", "/sessions/"+url.PathEscape(session)+"/invoices?pageSize=10", nil, &a); err != nil {
		return "", err
	}
	for _, i := range a.Invoices {
		if i.InvoiceHash == Hash(xml) {
			return i.ReferenceNumber, nil
		}
	}
	return "", nil
}

// Result is KSeF's verdict on an invoice.
type Result struct {
	Accepted   bool
	KSeFNumber string
	AcceptedAt time.Time
	Reason     string // of a refusal
}

// Wait waits for the verdict. An error means that it isn't known yet.
func (c *Client) Wait(ctx context.Context, session, reference string) (*Result, error) {
	for {
		var a struct {
			KSeFNumber      string    `json:"ksefNumber"`
			AcquisitionDate time.Time `json:"acquisitionDate"`
			Status          status    `json:"status"`
		}
		if err := c.authed(ctx, "GET", invoicePath(session, reference), nil, &a); err != nil {
			return nil, err
		}
		switch {
		case a.Status.Code == 200 && a.KSeFNumber != "":
			return &Result{Accepted: true, KSeFNumber: a.KSeFNumber, AcceptedAt: a.AcquisitionDate}, nil
		case a.Status.Code >= 400:
			return &Result{Reason: fmt.Sprintf("%s (kod %d)", a.Status, a.Status.Code)}, nil
		}
		if err := sleep(ctx, c.poll); err != nil {
			return nil, fmt.Errorf("KSeF jeszcze przetwarza fakturę: %w", err)
		}
	}
}

// UPO is the official receipt of an accepted invoice.
func (c *Client) UPO(ctx context.Context, session, reference string) ([]byte, error) {
	var upo []byte
	err := c.authed(ctx, "GET", invoicePath(session, reference)+"/upo", nil, &upo)
	return upo, err
}

func invoicePath(session, reference string) string {
	return "/sessions/" + url.PathEscape(session) + "/invoices/" + url.PathEscape(reference)
}
