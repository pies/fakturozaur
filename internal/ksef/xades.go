package ksef

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"strings"
	"time"
)

const (
	dsNS    = "http://www.w3.org/2000/09/xmldsig#"
	xadesNS = "http://uri.etsi.org/01903/v1.3.2#"
	excC14N = "http://www.w3.org/2001/10/xml-exc-c14n#"
	sha256N = "http://www.w3.org/2001/04/xmlenc#sha256"
)

func b64(b []byte) string { return base64.StdEncoding.EncodeToString(b) }

func digest(s string) string {
	h := sha256.Sum256([]byte(s))
	return b64(h[:])
}

func escape(s string) string {
	var b strings.Builder
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

// authRequest is the signed document that logs in to a company with a certificate.
//
// Everything that gets hashed is written in the form of exclusive canonical XML from the
// start (no spaces, namespaces where they are first used, no short empty elements), so
// there is no need for a canonicalizer.
func authRequest(challenge, nip string, cert *x509.Certificate, key crypto.Signer, now time.Time) ([]byte, error) {
	root := `<AuthTokenRequest xmlns="http://ksef.mf.gov.pl/auth/token/2.0">`
	body := `<Challenge>` + escape(challenge) + `</Challenge>` +
		`<ContextIdentifier><Nip>` + escape(nip) + `</Nip></ContextIdentifier>` +
		`<SubjectIdentifierType>certificateSubject</SubjectIdentifierType>`
	const end = `</AuthTokenRequest>`

	var issuer pkix.RDNSequence
	if _, err := asn1.Unmarshal(cert.RawIssuer, &issuer); err != nil {
		return nil, fmt.Errorf("wystawca certyfikatu: %w", err)
	}
	ds := func(name, attrs, content string) string {
		return `<ds:` + name + ` xmlns:ds="` + dsNS + `"` + attrs + `>` + content + `</ds:` + name + `>`
	}
	certHash := sha256.Sum256(cert.Raw)
	props := `<xades:SignedProperties xmlns:xades="` + xadesNS + `" Id="SignedProperties"><xades:SignedSignatureProperties>` +
		`<xades:SigningTime>` + now.UTC().Format("2006-01-02T15:04:05Z") + `</xades:SigningTime>` +
		`<xades:SigningCertificate><xades:Cert><xades:CertDigest>` +
		ds("DigestMethod", ` Algorithm="`+sha256N+`"`, "") + ds("DigestValue", "", b64(certHash[:])) +
		`</xades:CertDigest><xades:IssuerSerial>` +
		ds("X509IssuerName", "", escape(issuer.String())) + ds("X509SerialNumber", "", cert.SerialNumber.String()) +
		`</xades:IssuerSerial></xades:Cert></xades:SigningCertificate></xades:SignedSignatureProperties></xades:SignedProperties>`

	var method string
	switch key.Public().(type) {
	case *rsa.PublicKey:
		method = "http://www.w3.org/2001/04/xmldsig-more#rsa-sha256"
	case *ecdsa.PublicKey:
		method = "http://www.w3.org/2001/04/xmldsig-more#ecdsa-sha256"
	default:
		return nil, fmt.Errorf("nieobsługiwany rodzaj klucza")
	}
	reference := func(attrs, transforms, value string) string {
		return `<ds:Reference` + attrs + `><ds:Transforms>` + transforms + `</ds:Transforms><ds:DigestMethod Algorithm="` + sha256N +
			`"></ds:DigestMethod><ds:DigestValue>` + value + `</ds:DigestValue></ds:Reference>`
	}
	c14n := `<ds:Transform Algorithm="` + excC14N + `"></ds:Transform>`
	info := `<ds:SignedInfo xmlns:ds="` + dsNS + `"><ds:CanonicalizationMethod Algorithm="` + excC14N + `"></ds:CanonicalizationMethod>` +
		`<ds:SignatureMethod Algorithm="` + method + `"></ds:SignatureMethod>` +
		reference(` URI=""`, `<ds:Transform Algorithm="`+dsNS+`enveloped-signature"></ds:Transform>`+c14n, digest(root+body+end)) +
		reference(` Type="http://uri.etsi.org/01903#SignedProperties" URI="#SignedProperties"`, c14n, digest(props)) +
		`</ds:SignedInfo>`

	hash := sha256.Sum256([]byte(info))
	var signature []byte
	var err error
	if ec, ok := key.(*ecdsa.PrivateKey); ok {
		// XML signatures have the two numbers side by side, not in ASN.1.
		r, s, e := ecdsa.Sign(rand.Reader, ec, hash[:])
		if err = e; err == nil {
			size := (ec.Curve.Params().BitSize + 7) / 8
			signature = make([]byte, 2*size)
			r.FillBytes(signature[:size])
			s.FillBytes(signature[size:])
		}
	} else {
		signature, err = key.Sign(rand.Reader, hash[:], crypto.SHA256)
	}
	if err != nil {
		return nil, err
	}
	return []byte(root + body + `<ds:Signature xmlns:ds="` + dsNS + `" Id="Signature">` + info +
		`<ds:SignatureValue>` + b64(signature) + `</ds:SignatureValue>` +
		`<ds:KeyInfo><ds:X509Data><ds:X509Certificate>` + b64(cert.Raw) + `</ds:X509Certificate></ds:X509Data></ds:KeyInfo>` +
		`<ds:Object><xades:QualifyingProperties xmlns:xades="` + xadesNS + `" Target="#Signature">` + props +
		`</xades:QualifyingProperties></ds:Object></ds:Signature>` + end), nil
}
