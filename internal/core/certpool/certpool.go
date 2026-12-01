// Package certpool builds a trust pool from a PEM file.
package certpool

import (
	"crypto/x509"
	"fmt"
	"os"
)

// FromFile is a pool of the certificates in path, added to the system roots when withSystem is set. A file without
// a certificate is an error, so a wrong path is told apart from a server that is not trusted.
func FromFile(path string, withSystem bool) (*x509.CertPool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	pool := x509.NewCertPool()
	if withSystem {
		if sys, err := x509.SystemCertPool(); err == nil {
			pool = sys
		}
	}

	if !pool.AppendCertsFromPEM(data) {
		return nil, fmt.Errorf("%s holds no certificate", path)
	}

	return pool, nil
}
