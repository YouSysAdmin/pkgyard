// Package crypto encrypts secrets at rest with AES-256-GCM and derives per-purpose subkeys from the operator's single
// secret. A stored value is base64(nonce||ciphertext).
package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"

	"github.com/yousysadmin/pkgyard/internal/core/digest"
)

// Purpose labels for DeriveKey, one per consumer so a key for one surface never validates on another.
const (
	KeyAtRest       = "pkgyard/at-rest/v1"
	KeySession      = "pkgyard/session-jwt/v1"
	KeySecondFactor = "pkgyard/second-factor/v1"
	KeyPasskey      = "pkgyard/passkey-ceremony/v1"
	KeyOIDCState    = "pkgyard/oidc-state/v1"
)

// ErrNoKey is returned when the service holds no key.
var ErrNoKey = errors.New("crypto: no encryption key configured")

// Service holds the cipher of the derived AES key, nil without a key.
type Service struct {
	gcm cipher.AEAD
}

// New derives the at-rest key from secret. An empty secret yields a service that refuses to work
// rather than one that stores base64.
func New(secret string) *Service { return NewFor(secret, KeyAtRest) }

// NewFor derives a service for one purpose, so what one seals no other opens.
func NewFor(secret, label string) *Service {
	if secret == "" {
		return &Service{}
	}

	key, err := deriveKey(secret, label)
	if err != nil {
		return &Service{}
	}

	gcm, err := gcmFor(key)
	if err != nil {
		return &Service{}
	}

	return &Service{gcm: gcm}
}

// Enabled reports whether a key is configured.
func (s *Service) Enabled() bool { return s.gcm != nil }

// Encrypt seals plaintext. Empty in, empty out.
func (s *Service) Encrypt(plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil
	}

	gcm := s.gcm
	if gcm == nil {
		return "", ErrNoKey
	}

	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("crypto: nonce: %w", err)
	}

	return base64.StdEncoding.EncodeToString(gcm.Seal(nonce, nonce, []byte(plaintext), nil)), nil
}

// Decrypt reverses Encrypt. Every failure is an error: there is no branch that hands back
// the stored bytes when they do not decrypt.
func (s *Service) Decrypt(stored string) (string, error) {
	if stored == "" {
		return "", nil
	}

	gcm := s.gcm
	if gcm == nil {
		return "", ErrNoKey
	}

	raw, err := base64.StdEncoding.DecodeString(stored)
	if err != nil {
		return "", fmt.Errorf("crypto: decode ciphertext: %w", err)
	}

	if len(raw) < gcm.NonceSize() {
		return "", errors.New("crypto: ciphertext too short")
	}

	pt, err := gcm.Open(nil, raw[:gcm.NonceSize()], raw[gcm.NonceSize():], nil)
	if err != nil {
		return "", fmt.Errorf("crypto: decrypt: %w", err)
	}

	return string(pt), nil
}

func gcmFor(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("crypto: new cipher: %w", err)
	}

	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("crypto: new gcm: %w", err)
	}

	return gcm, nil
}

// DeriveKey expands the operator's secret into a per-purpose subkey via HKDF-SHA256, hex encoded.
// Empty in, empty out, so a consumer handed no secret reports itself disabled rather than signing with
// a key anyone can compute from the label.
func DeriveKey(secret, label string) string {
	if secret == "" {
		return ""
	}

	out, err := deriveKey(secret, label)
	if err != nil {
		return ""
	}

	return hex.EncodeToString(out)
}

// deriveKey is the 32 bytes DeriveKey writes as hex.
func deriveKey(secret, label string) ([]byte, error) {
	return hkdf.Key(sha256.New, []byte(secret), nil, label, 32)
}

// RandomToken returns n random bytes as URL-safe base64, for access tokens and the like. crypto/rand never fails.
func RandomToken(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)

	return base64.RawURLEncoding.EncodeToString(b)
}

// RandomHex returns n random bytes as hex.
func RandomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)

	return hex.EncodeToString(b)
}

// HashToken is the stored form of a bearer token: sha256, hex. Fast on purpose,
// a token is already random and needs no stretching.
func HashToken(token string) string {
	return digest.Hex([]byte(token))
}

// SealJSON is v as JSON, encrypted.
func (s *Service) SealJSON(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}

	return s.Encrypt(string(b))
}

// OpenJSON decrypts what SealJSON made into v.
func (s *Service) OpenJSON(sealed string, v any) error {
	plain, err := s.Decrypt(sealed)
	if err != nil {
		return err
	}

	return json.Unmarshal([]byte(plain), v)
}
