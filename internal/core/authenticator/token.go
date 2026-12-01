package authenticator

import (
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// Claims is the session payload.
type Claims struct {
	UserID    string
	Email     string
	SessionID string
	Expiry    time.Time

	// CLI marks a token made for the CLI, which is only ever sent as a bearer header.
	CLI bool
}

// Issuer and audience pin tokens to this product, so a token minted by a sibling service
// sharing a secret does not validate here.
const (
	jwtIssuer   = "pkgyard"
	jwtAudience = "pkgyard-session"
)

// CreateToken signs a session JWT. sessionID becomes jti and names the sessions row that makes the token revocable.
// cli marks a token for the CLI.
func CreateToken(secret, userID, email, sessionID string, ttl time.Duration, cli bool) (string, error) {
	if secret == "" {
		return "", errors.New("jwt secret not configured")
	}

	if sessionID == "" {
		return "", errors.New("session id is required")
	}

	now := time.Now()
	claims := jwt.MapClaims{
		"user_id": userID,
		"email":   email,
		"jti":     sessionID,
		"iss":     jwtIssuer,
		"aud":     jwtAudience,
		"iat":     now.Unix(),
		"nbf":     now.Unix(),
		"exp":     now.Add(ttl).Unix(),
	}
	if cli {
		claims["cli"] = true
	}

	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(secret))
}

// ParseToken verifies the signature and the pinned claims. HS256 only, our issuer and audience, and exp required.
func ParseToken(secret, raw string) (*Claims, error) {
	if raw == "" {
		return nil, errors.New("empty token")
	}

	if secret == "" {
		return nil, errors.New("jwt secret not configured")
	}

	mc := jwt.MapClaims{}
	parsed, err := jwt.ParseWithClaims(raw, mc, func(*jwt.Token) (any, error) {
		return []byte(secret), nil
	},
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithIssuer(jwtIssuer),
		jwt.WithAudience(jwtAudience),
		jwt.WithExpirationRequired(),
	)
	if err != nil {
		return nil, err
	}

	if !parsed.Valid {
		return nil, errors.New("invalid token")
	}

	uid, _ := mc["user_id"].(string)
	jti, _ := mc["jti"].(string)
	if uid == "" || jti == "" {
		return nil, errors.New("token lacks a user or a session")
	}

	exp, err := mc.GetExpirationTime()
	if err != nil || exp == nil {
		return nil, fmt.Errorf("invalid token exp: %w", err)
	}

	email, _ := mc["email"].(string)
	cli, _ := mc["cli"].(bool)

	return &Claims{UserID: uid, Email: email, SessionID: jti, Expiry: exp.Time, CLI: cli}, nil
}
