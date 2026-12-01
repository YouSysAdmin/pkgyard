// Package oidc is single sign-on to the console through one OpenID Connect provider:
// discovery, the authorization code redirect with PKCE and a nonce, ID token verification, and the allowlist.
//
// State, nonce and the PKCE verifier ride the round trip in a short signed cookie,
// so the flow keeps nothing on the server.
package oidc

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	gooidc "github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/yousysadmin/pkgyard/internal/core/crypto"
	"github.com/yousysadmin/pkgyard/internal/core/netproxy"
)

// Config is the provider as the server configuration names it.
type Config struct {
	Issuer               string
	ClientID             string
	ClientSecret         string
	RedirectURL          string
	Scopes               []string
	RequireEmailVerified bool
	AllowedDomains       []string
	AllowedEmails        []string
	GroupsClaim          string
	AllowedGroups        []string
}

// StartPath and CallbackPath are the console routes of the flow. The callback is the redirect
// URI registered at the provider.
const (
	StartPath    = "/app/api/auth/oidc/start"
	CallbackPath = "/app/api/auth/oidc/callback"
)

// StateCookie carries state, nonce and verifier across the round trip.
const StateCookie = "pkgyard_oidc_state"

// StateTTL is how long a person may stay on the provider's page, enough for its own second factor.
const StateTTL = 10 * time.Minute

// HTTPTimeout bounds every call to the provider.
const HTTPTimeout = 15 * time.Second

// Provider is the discovered provider. Discovery is a round trip to the issuer, so it runs on the first sign-in
// and is kept, and a failure is retried on the next.
type Provider struct {
	cfg    Config
	client *http.Client

	mu       sync.Mutex
	oauth2   *oauth2.Config
	verifier *gooidc.IDTokenVerifier

	// flight is the discovery in progress, nil for none: one runs at a time and whoever comes meanwhile takes its
	// answer.
	flight *discovery
}

// discovery is one round trip to the issuer. done closes when it ends, err says how.
type discovery struct {
	done chan struct{}
	err  error
}

// New prepares a provider without contacting it.
func New(cfg Config) *Provider {
	return &Provider{cfg: cfg, client: netproxy.Client(HTTPTimeout)}
}

// Config returns the configuration the provider was built from.
func (p *Provider) Config() Config { return p.cfg }

func (p *Provider) ctx(ctx context.Context) context.Context {
	return gooidc.ClientContext(ctx, p.client)
}

// discover answers the discovered provider, running discovery until it once succeeds. The lock is not held across
// the round trip: a sign-in that comes while one runs waits for that one and takes its answer, an error too.
func (p *Provider) discover(ctx context.Context) (*oauth2.Config, *gooidc.IDTokenVerifier, error) {
	p.mu.Lock()
	if p.oauth2 != nil {
		defer p.mu.Unlock()

		return p.oauth2, p.verifier, nil
	}

	f := p.flight
	if f != nil {
		p.mu.Unlock()

		select {
		case <-f.done:
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		}

		if f.err != nil {
			return nil, nil, f.err
		}

		p.mu.Lock()
		defer p.mu.Unlock()

		return p.oauth2, p.verifier, nil
	}

	f = &discovery{done: make(chan struct{})}
	p.flight = f
	p.mu.Unlock()

	// The provider's background key fetches outlive this request.
	prov, err := gooidc.NewProvider(p.ctx(context.WithoutCancel(ctx)), p.cfg.Issuer)

	p.mu.Lock()
	defer p.mu.Unlock()
	defer close(f.done)

	p.flight = nil
	if err != nil {
		f.err = fmt.Errorf("discovery at %s: %w", p.cfg.Issuer, err)

		return nil, nil, f.err
	}

	scopes := p.cfg.Scopes
	if len(scopes) == 0 {
		scopes = []string{gooidc.ScopeOpenID, "email", "profile"}
	}

	p.oauth2 = &oauth2.Config{
		ClientID:     p.cfg.ClientID,
		ClientSecret: p.cfg.ClientSecret,
		RedirectURL:  p.cfg.RedirectURL,
		Endpoint:     prov.Endpoint(),
		Scopes:       scopes,
	}
	p.verifier = prov.Verifier(&gooidc.Config{ClientID: p.cfg.ClientID})

	return p.oauth2, p.verifier, nil
}

// Authorize returns the provider's URL to send the browser to and the signed cookie value the callback reads back.
func (p *Provider) Authorize(ctx context.Context, secret []byte) (string, string, error) {
	oc, _, err := p.discover(ctx)
	if err != nil {
		return "", "", err
	}

	st := state{State: crypto.RandomHex(16), Nonce: crypto.RandomHex(16), Verifier: crypto.RandomToken(32)}
	redirect := oc.AuthCodeURL(st.State,
		oauth2.S256ChallengeOption(st.Verifier),
		gooidc.Nonce(st.Nonce),
	)

	return redirect, signState(st, secret, time.Now().Add(StateTTL)), nil
}

// Claims is what the callback decides by.
type Claims struct {
	Subject       string         `json:"sub"`
	Email         string         `json:"email"`
	EmailVerified bool           `json:"email_verified"`
	Name          string         `json:"name"`
	Raw           map[string]any `json:"-"`
}

// Exchange checks the returned state against the cookie, trades the code for tokens and verifies the ID token:
// signature, audience, expiry and nonce.
func (p *Provider) Exchange(ctx context.Context, secret []byte, returnedState, code, cookie string) (*Claims, error) {
	st, err := verifyState(cookie, secret)
	if err != nil {
		return nil, fmt.Errorf("state cookie: %w", err)
	}

	if st.State == "" || st.State != returnedState {
		return nil, errors.New("state mismatch")
	}

	oc, verifier, err := p.discover(ctx)
	if err != nil {
		return nil, err
	}

	tok, err := oc.Exchange(p.ctx(ctx), code, oauth2.VerifierOption(st.Verifier))
	if err != nil {
		return nil, fmt.Errorf("token exchange: %w", err)
	}

	raw, ok := tok.Extra("id_token").(string)
	if !ok || raw == "" {
		return nil, errors.New("no id_token in the token response")
	}

	idTok, err := verifier.Verify(p.ctx(ctx), raw)
	if err != nil {
		return nil, fmt.Errorf("id_token: %w", err)
	}

	if idTok.Nonce != st.Nonce {
		return nil, errors.New("nonce mismatch")
	}

	var c Claims
	if err := idTok.Claims(&c); err != nil {
		return nil, fmt.Errorf("id_token claims: %w", err)
	}

	if err := idTok.Claims(&c.Raw); err != nil {
		return nil, fmt.Errorf("id_token claims: %w", err)
	}

	if c.Subject == "" {
		return nil, errors.New("id_token has no sub")
	}

	c.Email = strings.ToLower(strings.TrimSpace(c.Email))

	return &c, nil
}

// Issuer is the issuer identities are recorded under.
func (p *Provider) Issuer() string { return p.cfg.Issuer }
