package oidc

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"
)

// state is what the round trip carries: state against a forged callback, the nonce binding the ID token
// to this request, and the PKCE verifier.
type state struct {
	State    string
	Nonce    string
	Verifier string
}

// signState is "state.nonce.verifier.exp.sig", an HMAC-SHA256 over the first four fields. None of them holds a dot.
func signState(s state, secret []byte, exp time.Time) string {
	body := strings.Join([]string{s.State, s.Nonce, s.Verifier, strconv.FormatInt(exp.Unix(), 10)}, ".")
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(body))

	return body + "." + hex.EncodeToString(mac.Sum(nil))
}

func verifyState(cookie string, secret []byte) (state, error) {
	parts := strings.Split(cookie, ".")
	if len(parts) != 5 {
		return state{}, errors.New("malformed")
	}

	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(strings.Join(parts[:4], ".")))
	got, err := hex.DecodeString(parts[4])
	if err != nil || !hmac.Equal(mac.Sum(nil), got) {
		return state{}, errors.New("bad signature")
	}

	exp, err := strconv.ParseInt(parts[3], 10, 64)
	if err != nil {
		return state{}, errors.New("bad expiry")
	}

	if time.Now().Unix() > exp {
		return state{}, errors.New("expired")
	}

	return state{State: parts[0], Nonce: parts[1], Verifier: parts[2]}, nil
}
