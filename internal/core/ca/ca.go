// Package ca is a small certificate authority. It signs the server certificate of the self TLS mode.
package ca

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"time"

	"github.com/yousysadmin/pkgyard/internal/core/digest"
)

// Lifetimes. The CA outlives any deployment and the server certificate is minted fresh at every boot.
const (
	CALifetime     = 20 * 365 * 24 * time.Hour
	ServerLifetime = 400 * 24 * time.Hour
)

// Authority holds the CA certificate and key.
type Authority struct {
	Cert *x509.Certificate
	Key  *ecdsa.PrivateKey
}

// New mints a fresh authority.
func New(commonName string) (*Authority, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}

	tmpl, now, err := baseTemplate(pkix.Name{CommonName: commonName, Organization: []string{"pkgyard"}})
	if err != nil {
		return nil, err
	}

	tmpl.NotAfter = now.Add(CALifetime)
	tmpl.IsCA, tmpl.BasicConstraintsValid = true, true
	tmpl.KeyUsage = x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature
	tmpl.MaxPathLen, tmpl.MaxPathLenZero = 0, true

	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}

	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}

	return &Authority{Cert: cert, Key: key}, nil
}

// Load parses a stored authority.
func Load(certPEM, keyPEM []byte) (*Authority, error) {
	cert, err := ParseCertPEM(certPEM)
	if err != nil {
		return nil, fmt.Errorf("ca cert: %w", err)
	}

	block, _ := pem.Decode(keyPEM)
	if block == nil || block.Type != "EC PRIVATE KEY" {
		return nil, errors.New("ca key: not an EC PRIVATE KEY block")
	}

	key, err := x509.ParseECPrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("ca key: %w", err)
	}

	return &Authority{Cert: cert, Key: key}, nil
}

// CertPEM renders the CA certificate.
func (a *Authority) CertPEM() []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: a.Cert.Raw})
}

// KeyPEM renders the CA key.
func (a *Authority) KeyPEM() ([]byte, error) {
	der, err := x509.MarshalECPrivateKey(a.Key)
	if err != nil {
		return nil, err
	}

	return pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}), nil
}

// Fingerprint is the sha256 of the CA certificate, hex.
func (a *Authority) Fingerprint() string {
	return Fingerprint(a.Cert)
}

// Fingerprint is the sha256 of a certificate, hex.
func Fingerprint(c *x509.Certificate) string {
	return digest.Hex(c.Raw)
}

// SignServer issues a server certificate for the names clients dial.
// Returned as PEM pairs ready for tls.X509KeyPair.
func (a *Authority) SignServer(hosts []string) (certPEM, keyPEM []byte, err error) {
	key, keyPEM, err := newKeyPEM()
	if err != nil {
		return nil, nil, err
	}

	tmpl, now, err := baseTemplate(pkix.Name{CommonName: "pkgyard-server", Organization: []string{"pkgyard"}})
	if err != nil {
		return nil, nil, err
	}

	tmpl.NotAfter = now.Add(ServerLifetime)
	tmpl.KeyUsage = x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment
	tmpl.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
	for _, h := range hosts {
		if ip := net.ParseIP(h); ip != nil {
			tmpl.IPAddresses = append(tmpl.IPAddresses, ip)

			continue
		}

		tmpl.DNSNames = append(tmpl.DNSNames, h)
	}

	der, err := x509.CreateCertificate(rand.Reader, tmpl, a.Cert, &key.PublicKey, a.Key)
	if err != nil {
		return nil, nil, err
	}

	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), keyPEM, nil
}

// baseTemplate starts a certificate: a fresh serial, the subject, and valid from five minutes ago, for a clock a
// little behind. now is the moment its lifetime counts from.
func baseTemplate(subject pkix.Name) (tmpl *x509.Certificate, now time.Time, err error) {
	serial, err := newSerial()
	if err != nil {
		return nil, now, err
	}

	now = time.Now()

	return &x509.Certificate{SerialNumber: serial, Subject: subject, NotBefore: now.Add(-5 * time.Minute)}, now, nil
}

// newKeyPEM generates a P-256 key and its PEM.
func newKeyPEM() (*ecdsa.PrivateKey, []byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}

	der, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, nil, err
	}

	return key, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}), nil
}

// ParseCertPEM decodes one certificate.
func ParseCertPEM(data []byte) (*x509.Certificate, error) {
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, errors.New("not a CERTIFICATE block")
	}

	return x509.ParseCertificate(block.Bytes)
}

// Pool wraps the CA certificate for tls.Config.
func (a *Authority) Pool() *x509.CertPool {
	p := x509.NewCertPool()
	p.AddCert(a.Cert)

	return p
}

func newSerial() (*big.Int, error) {
	limit := new(big.Int).Lsh(big.NewInt(1), 128)

	return rand.Int(rand.Reader, limit)
}
