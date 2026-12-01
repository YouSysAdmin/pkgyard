package ca

import (
	"crypto/x509"
	"encoding/pem"
	"testing"
)

// A server certificate names the hosts it was asked for and chains to the authority.
func TestSignServer(t *testing.T) {
	a, err := New("test")
	if err != nil {
		t.Fatal(err)
	}

	certPEM, _, err := a.SignServer([]string{"pkgyard.example.com", "10.0.0.5"})
	if err != nil {
		t.Fatal(err)
	}

	block, _ := pem.Decode(certPEM)
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}

	roots := x509.NewCertPool()
	roots.AddCert(a.Cert)
	if _, err := cert.Verify(x509.VerifyOptions{Roots: roots, DNSName: "pkgyard.example.com"}); err != nil {
		t.Fatal(err)
	}

	if len(cert.IPAddresses) != 1 || cert.IPAddresses[0].String() != "10.0.0.5" {
		t.Errorf("ip names = %v", cert.IPAddresses)
	}
}
