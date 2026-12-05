package ksef

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/youmark/pkcs8"
)

// Credentials log a company in: a certificate with its key, or a token.
type Credentials struct {
	Token string `json:"token,omitempty"`
	Cert  []byte `json:"cert,omitempty"` // DER
	Key   []byte `json:"key,omitempty"`  // PKCS#8, not encrypted: it is kept in the keyring
}

// Describe says what the credentials are.
func (c *Credentials) Describe() string {
	if c.Token != "" {
		return "Token KSeF"
	}
	cert, err := x509.ParseCertificate(c.Cert)
	if err != nil {
		return "Nieczytelny certyfikat"
	}
	return "Certyfikat ważny do " + cert.NotAfter.Local().Format("2.01.2006")
}

func (c *Credentials) pair() (*x509.Certificate, crypto.Signer, error) {
	cert, err := x509.ParseCertificate(c.Cert)
	if err != nil {
		return nil, nil, fmt.Errorf("certyfikat: %w", err)
	}
	key, err := x509.ParsePKCS8PrivateKey(c.Key)
	if err != nil {
		return nil, nil, fmt.Errorf("klucz certyfikatu: %w", err)
	}
	signer, ok := key.(crypto.Signer)
	if !ok {
		return nil, nil, errors.New("nieobsługiwany rodzaj klucza")
	}
	return cert, signer, nil
}

// ReadCertificate makes credentials of the .crt and .key files from KSeF.
func ReadCertificate(certFile, keyFile []byte, password string) (*Credentials, error) {
	der := certFile
	if b, _ := pem.Decode(certFile); b != nil {
		der = b.Bytes
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, errors.New("plik certyfikatu jest nieczytelny (wybierz plik .crt pobrany z KSeF)")
	}
	if time.Now().After(cert.NotAfter) {
		return nil, fmt.Errorf("certyfikat stracił ważność %s", cert.NotAfter.Local().Format("2.01.2006"))
	}
	der = keyFile
	legacy := false
	if b, _ := pem.Decode(keyFile); b != nil {
		der = b.Bytes
		legacy = strings.Contains(b.Headers["Proc-Type"], "ENCRYPTED")
	}
	if legacy {
		return nil, errors.New("klucz jest w starym formacie PEM; przekonwertuj go poleceniem openssl pkcs8 -topk8")
	}
	var key any
	if key, err = x509.ParsePKCS8PrivateKey(der); err != nil {
		if key, err = x509.ParseECPrivateKey(der); err != nil {
			if key, err = x509.ParsePKCS1PrivateKey(der); err != nil {
				if key, err = pkcs8.ParsePKCS8PrivateKey(der, []byte(password)); err != nil {
					return nil, errors.New("nie można otworzyć klucza: złe hasło albo zły plik")
				}
			}
		}
	}
	signer, ok := key.(crypto.Signer)
	if !ok {
		return nil, errors.New("nieobsługiwany rodzaj klucza")
	}
	if pub, ok := signer.Public().(interface{ Equal(crypto.PublicKey) bool }); !ok || !pub.Equal(cert.PublicKey) {
		return nil, errors.New("klucz nie pasuje do certyfikatu")
	}
	plain, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	return &Credentials{Cert: cert.Raw, Key: plain}, nil
}

// TestCertificate makes a company seal that only KSeF's test environment accepts.
func TestCertificate(nip, name string) (*Credentials, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return nil, err
	}
	if r := []rune(name); len(r) > 60 { // the limit of these fields is 64
		name = string(r[:60])
	}
	subject := pkix.Name{Country: []string{"PL"}, Organization: []string{name}, CommonName: name,
		ExtraNames: []pkix.AttributeTypeAndValue{{Type: asn1.ObjectIdentifier{2, 5, 4, 97}, Value: "VATPL-" + nip}}}
	now := time.Now()
	t := &x509.Certificate{SerialNumber: serial, Subject: subject, NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(2, 0, 0),
		KeyUsage: x509.KeyUsageDigitalSignature}
	cert, err := x509.CreateCertificate(rand.Reader, t, t, key.Public(), key)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	return &Credentials{Cert: cert, Key: der}, err
}
