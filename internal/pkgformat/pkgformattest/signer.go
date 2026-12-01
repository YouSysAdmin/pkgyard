// Package pkgformattest holds what the format tests share.
package pkgformattest

import (
	"crypto"
	"io"
)

// Signer stands for a key in an index test: a clear signature is CLEAR and the data, a detached one SIG.
type Signer struct{}

func (Signer) ClearSign(d []byte) ([]byte, error)            { return append([]byte("CLEAR\n"), d...), nil }
func (Signer) DetachSign([]byte) ([]byte, error)             { return []byte("SIG"), nil }
func (Signer) DetachSignBinary([]byte) ([]byte, error)       { return []byte("SIG"), nil }
func (Signer) DetachSignReader(io.Reader) ([]byte, error)    { return []byte("SIG"), nil }
func (Signer) SignPKCS1(crypto.Hash, []byte) ([]byte, error) { return []byte("RSASIG"), nil }
func (Signer) RSAKeyName() string                            { return "test.rsa.pub" }
