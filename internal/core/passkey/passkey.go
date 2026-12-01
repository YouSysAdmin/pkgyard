// Package passkey wraps go-webauthn for passkeys as a SECOND factor. A sign-in always starts with the password,
// so a ceremony here knows the account and asks only for its own credentials. Nothing here signs anyone in on its own.
//
// The relying party is built per request from the browser's Origin, which is what the browser signs into the client
// data, so the check matches what the authenticator bound. The caller pins that Origin to server.public_url.
package passkey

import (
	"bytes"
	"encoding/json/v2"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
)

// displayName is what the authenticator shows when it asks.
const displayName = "PkgYard"

// Re-exported so the handlers never import go-webauthn.
type (
	Credential          = webauthn.Credential
	SessionData         = webauthn.SessionData
	CredentialCreation  = protocol.CredentialCreation
	CredentialAssertion = protocol.CredentialAssertion
)

// CeremonyTimeout is how long a challenge stays answerable, enforced by the library
// and not only advertised to the browser.
const CeremonyTimeout = 5 * time.Minute

// EncodeCredential is the stored form of a credential.
func EncodeCredential(c *Credential) (string, error) {
	b, err := json.Marshal(c)

	return string(b), err
}

// DecodeCredential reads a stored credential back.
func DecodeCredential(raw string) (*Credential, error) {
	var c Credential
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		return nil, err
	}

	return &c, nil
}

// Service is a relying party bound to one (rpID, origin).
type Service struct{ wa *webauthn.WebAuthn }

// New builds the relying party for rpID (the host) and origin (the exact scheme://host[:port] the browser used).
func New(rpID, origin string) (*Service, error) {
	wa, err := webauthn.New(&webauthn.Config{
		RPID:          rpID,
		RPDisplayName: displayName,
		RPOrigins:     []string{origin},
		Timeouts: webauthn.TimeoutsConfig{
			Login:        webauthn.TimeoutConfig{Enforce: true, Timeout: CeremonyTimeout, TimeoutUVD: CeremonyTimeout},
			Registration: webauthn.TimeoutConfig{Enforce: true, Timeout: CeremonyTimeout, TimeoutUVD: CeremonyTimeout},
		},
	})
	if err != nil {
		return nil, err
	}

	return &Service{wa: wa}, nil
}

// User adapts an account to webauthn.User. The handle is the account id.
type User struct {
	Handle []byte
	Name   string
	Creds  []Credential
}

// WebAuthnID implements webauthn.User.
func (u *User) WebAuthnID() []byte { return u.Handle }

// WebAuthnName implements webauthn.User.
func (u *User) WebAuthnName() string { return u.Name }

// WebAuthnDisplayName implements webauthn.User.
func (u *User) WebAuthnDisplayName() string { return u.Name }

// WebAuthnCredentials implements webauthn.User.
func (u *User) WebAuthnCredentials() []Credential { return u.Creds }

// BeginRegistration starts enrolling a passkey, excluding the ones the account holds.
// A second factor needs possession, not a resident key or user verification, so a plain security key qualifies too,
// and a platform authenticator still verifies when it can.
func (s *Service) BeginRegistration(u *User) (*CredentialCreation, *SessionData, error) {
	exclude := make([]protocol.CredentialDescriptor, 0, len(u.Creds))
	for i := range u.Creds {
		exclude = append(exclude, u.Creds[i].Descriptor())
	}

	return s.wa.BeginRegistration(u,
		webauthn.WithAuthenticatorSelection(protocol.AuthenticatorSelection{
			ResidentKey:      protocol.ResidentKeyRequirementDiscouraged,
			UserVerification: protocol.VerificationPreferred,
		}),
		webauthn.WithExclusions(exclude),
	)
}

// FinishRegistration verifies the attestation in body and returns the new credential.
func (s *Service) FinishRegistration(u *User, sess SessionData, body []byte) (*Credential, error) {
	parsed, err := protocol.ParseCredentialCreationResponseBody(bytes.NewReader(body))
	if err != nil {
		return nil, err
	}

	return s.wa.CreateCredential(u, sess, parsed)
}

// BeginLogin starts an assertion over the account's own credentials.
func (s *Service) BeginLogin(u *User) (*CredentialAssertion, *SessionData, error) {
	return s.wa.BeginLogin(u, webauthn.WithUserVerification(protocol.VerificationPreferred))
}

// FinishLogin verifies the assertion in body against the account and returns the credential
// that signed, with its new counter.
func (s *Service) FinishLogin(u *User, sess SessionData, body []byte) (*Credential, error) {
	parsed, err := protocol.ParseCredentialRequestResponseBody(bytes.NewReader(body))
	if err != nil {
		return nil, err
	}

	return s.wa.ValidateLogin(u, sess, parsed)
}
