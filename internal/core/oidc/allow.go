package oidc

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Admit checks the claims against the allowlist and returns why it refused, for the audit trail.
// The person is told only that access was denied. With every list empty the provider alone decides.
func (p *Provider) Admit(c *Claims) error {
	cfg := p.cfg
	if cfg.RequireEmailVerified && !c.EmailVerified {
		return errors.New("email_verified is false")
	}

	if c.Email == "" {
		return errors.New("the id_token has no email")
	}

	if len(cfg.AllowedEmails) > 0 && slices.Contains(lower(cfg.AllowedEmails), c.Email) {
		return nil
	}

	if len(cfg.AllowedEmails) > 0 && len(cfg.AllowedDomains) == 0 && len(cfg.AllowedGroups) == 0 {
		return fmt.Errorf("%s is not in allowed_emails", c.Email)
	}

	if len(cfg.AllowedDomains) > 0 {
		_, host, _ := strings.Cut(c.Email, "@")
		if !slices.Contains(lower(cfg.AllowedDomains), host) {
			return fmt.Errorf("domain %s is not in allowed_domains", host)
		}
	}

	if len(cfg.AllowedGroups) > 0 && !p.InGroups(c, cfg.AllowedGroups) {
		return fmt.Errorf("none of the groups in claim %s is in allowed_groups", cfg.GroupsClaim)
	}

	return nil
}

// InGroups reports whether the claims name one of groups, compared without case.
func (p *Provider) InGroups(c *Claims, groups []string) bool {
	want := lower(groups)

	return slices.ContainsFunc(Groups(c.Raw, p.cfg.GroupsClaim), func(g string) bool {
		return slices.Contains(want, strings.ToLower(strings.TrimSpace(g)))
	})
}

// Groups reads a claim holding a list of strings, or one string.
func Groups(raw map[string]any, claim string) []string {
	switch t := raw[claim].(type) {
	case string:
		return []string{t}
	case []string:
		return t
	case []any:
		out := make([]string, 0, len(t))
		for _, v := range t {
			if s, ok := v.(string); ok {
				out = append(out, s)
			}
		}

		return out
	}

	return nil
}

func lower(in []string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = strings.ToLower(strings.TrimSpace(s))
	}

	return out
}
