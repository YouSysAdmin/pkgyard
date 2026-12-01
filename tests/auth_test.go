package tests

import (
	"bytes"
	"encoding/json/v2"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"

	"github.com/yousysadmin/pkgyard/internal/core/crypto"
	"github.com/yousysadmin/pkgyard/internal/core/env"
	"github.com/yousysadmin/pkgyard/internal/core/ids"
	"github.com/yousysadmin/pkgyard/internal/database/dbtest"
	"github.com/yousysadmin/pkgyard/internal/domain/auth"
	usermodel "github.com/yousysadmin/pkgyard/internal/models/user"
	"github.com/yousysadmin/pkgyard/internal/server"
)

type authClient struct {
	t   *testing.T
	srv *server.Server
}

// call sends a JSON request, with a bearer token when one is given, and decodes the answer into a map.
func (a authClient) call(method, path, token string, body any) (int, map[string]any) {
	a.t.Helper()
	code, out, _ := a.send(method, path, token, nil, body)

	return code, out
}

// send is call with cookies sent along, and returns the cookies the answer set, by name.
func (a authClient) send(method, path, token string, cookies map[string]string, body any) (int, map[string]any, map[string]string) {
	a.t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}

	req := httptest.NewRequest(method, path, r)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	for name, value := range cookies {
		req.AddCookie(&http.Cookie{Name: name, Value: value})
	}

	res, err := a.srv.App().Test(req)
	if err != nil {
		a.t.Fatal(err)
	}

	defer func() { _ = res.Body.Close() }()

	out := map[string]any{}
	_ = json.UnmarshalRead(res.Body, &out)
	set := map[string]string{}
	for _, ck := range res.Cookies() {
		set[ck.Name] = ck.Value
	}

	return res.StatusCode, out, set
}

// sessionToken signs in with a password, the way the console does, and returns the session the cookie holds, under
// its bare name or its __Host- one on an https console. The answer itself never carries a token.
func sessionToken(t *testing.T, srv *server.Server, email, password string) string {
	t.Helper()
	code, out, set := authClient{t: t, srv: srv}.send("POST", "/app/api/auth/login", "", nil, map[string]string{"email": email, "password": password})
	tok := set[auth.CookieName] + set["__Host-"+auth.CookieName]
	if code != 200 || tok == "" || out["token"] != nil {
		t.Fatalf("login: %d %v %v", code, out, set)
	}

	return tok
}

// The password comes first, then the authenticator. A code is good once, a recovery code is good once,
// and an account that owes a second factor reaches only its account page.
func TestSecondFactorSignIn(t *testing.T) {
	db, st := dbtest.Open(t)
	defer func() { _ = db.Close() }()

	ctx := t.Context()
	cfg := &env.Config{}
	cfg.Auth.JWTSecret = "test-secret-test-secret-test-secret-0"
	cfg.Auth.ConsoleSessionTTL, cfg.Auth.CLISessionTTL = time.Hour, time.Hour
	cfg.RateLimit.LoginPerMinute = 1000
	rt := &env.Runtime{Config: cfg, Log: slog.New(slog.DiscardHandler), Store: st, Crypto: crypto.New("at-rest-key-at-rest-key-at-rest-key-0")}
	a := authClient{t: t, srv: server.New(rt)}

	email := "twofa-" + ids.New()[:8] + "@example.com"
	hash, _ := auth.HashPassword("correct horse battery")
	u := &usermodel.User{ID: ids.New(), Email: email, PasswordHash: hash, Role: usermodel.RoleMember}
	must(t, st.User.Put(ctx, u))
	login := map[string]string{"email": email, "password": "correct horse battery"}

	tok := sessionToken(t, a.srv, email, "correct horse battery")
	code, out := a.call("POST", "/app/api/auth/totp/setup", tok, map[string]string{"password": "wrong password"})
	if code != http.StatusForbidden {
		t.Fatalf("setup with a wrong password: %d %v", code, out)
	}

	code, out = a.call("POST", "/app/api/auth/totp/setup", tok, map[string]string{"password": "correct horse battery"})
	secret, _ := out["secret"].(string)
	if code != 200 || secret == "" {
		t.Fatalf("setup: %d %v", code, out)
	}

	now, _ := totp.GenerateCode(secret, time.Now())
	code, out = a.call("POST", "/app/api/auth/totp/enable", tok, map[string]string{"code": now})
	recovery, _ := out["recovery_codes"].([]any)
	if code != 200 || len(recovery) != 10 {
		t.Fatalf("enable: %d %v", code, out)
	}

	// The password alone no longer opens a session, and the challenge lives in a cookie only.
	code, out, set := a.send("POST", "/app/api/auth/login", "", nil, login)
	sf, _ := out["second_factor"].(map[string]any)
	if code != 200 || set[auth.CookieName] != "" || sf == nil || sf["token"] != nil || set[auth.PendingCookie] == "" {
		t.Fatalf("login with an authenticator: %d %v %v", code, out, set)
	}

	pending := map[string]string{auth.PendingCookie: set[auth.PendingCookie]}
	code, _, _ = a.send("POST", "/app/api/auth/2fa", "", pending, map[string]string{"code": now})
	if code != http.StatusUnauthorized {
		t.Fatalf("the code that enabled the authenticator signed in: %d", code)
	}

	if code, _ := a.call("POST", "/app/api/auth/2fa", "", map[string]string{"code": now}); code != http.StatusUnauthorized {
		t.Fatalf("a second step without the challenge cookie: %d", code)
	}

	next, _ := totp.GenerateCode(secret, time.Now().Add(30*time.Second))
	code, out, set = a.send("POST", "/app/api/auth/2fa", "", pending, map[string]string{"code": next})
	if code != 200 || set[auth.CookieName] == "" || out["token"] != nil {
		t.Fatalf("second step: %d %v %v", code, out, set)
	}

	code, _, _ = a.send("POST", "/app/api/auth/2fa", "", pending, map[string]string{"code": next})
	if code != http.StatusUnauthorized {
		t.Fatalf("a replayed code signed in: %d", code)
	}

	// A challenge answered once opens no second session, whatever code comes with it.
	rc := recovery[0].(string)
	if code, _, _ := a.send("POST", "/app/api/auth/2fa", "", pending, map[string]string{"code": recovery[1].(string)}); code != http.StatusUnauthorized {
		t.Fatalf("a spent challenge signed in again: %d", code)
	}

	challenge := func() map[string]string {
		t.Helper()
		_, _, set := a.send("POST", "/app/api/auth/login", "", nil, login)

		return map[string]string{auth.PendingCookie: set[auth.PendingCookie]}
	}

	code, out, set = a.send("POST", "/app/api/auth/2fa", "", challenge(), map[string]string{"code": rc})
	if code != 200 {
		t.Fatalf("recovery code: %d %v", code, out)
	}

	session := set[auth.CookieName]
	code, _, _ = a.send("POST", "/app/api/auth/2fa", "", challenge(), map[string]string{"code": rc})
	if code != http.StatusUnauthorized {
		t.Fatalf("a spent recovery code signed in: %d", code)
	}

	// A password changed while the challenge waits ends it.
	waiting := challenge()
	newHash, _ := auth.HashPassword("another horse battery")
	must(t, st.User.SetPassword(ctx, u.ID, newHash))
	if code, _, _ := a.send("POST", "/app/api/auth/2fa", "", waiting, map[string]string{"code": recovery[2].(string)}); code != http.StatusUnauthorized {
		t.Fatalf("a challenge outlived the password: %d", code)
	}

	must(t, st.User.SetPassword(ctx, u.ID, hash))

	code, _, _ = a.send("POST", "/app/api/auth/2fa", "", map[string]string{auth.PendingCookie: "forged"}, map[string]string{"code": next})
	if code != http.StatusUnauthorized {
		t.Fatalf("a forged challenge was accepted: %d", code)
	}

	_, out = a.call("GET", "/app/api/auth/me", session, nil)
	if out["recovery_codes"] != float64(9) {
		t.Fatalf("recovery codes left: %v", out)
	}

	// An account without a second factor, where one is required.
	cfg.Auth.RequireSecondFactor = true
	plain := &usermodel.User{ID: ids.New(), Email: "plain-" + ids.New()[:8] + "@example.com", PasswordHash: hash, Role: usermodel.RoleAdmin}
	must(t, st.User.Put(ctx, plain))
	ptok := sessionToken(t, a.srv, plain.Email, "correct horse battery")
	if code, _ := a.call("GET", "/api/v1/projects", ptok, nil); code != http.StatusForbidden {
		t.Fatalf("an account owing a second factor read projects: %d", code)
	}

	if code, out := a.call("GET", "/app/api/auth/me", ptok, nil); code != 200 || out["second_factor_required"] != true {
		t.Fatalf("me for an account owing a second factor: %d %v", code, out)
	}

	cfg.Auth.RequireSecondFactor = false

	// An administrator resets the first account's second factor.
	code, out = a.call("PATCH", "/api/v1/users/"+u.ID, ptok, map[string]any{"reset_second_factor": true})
	if user, _ := out["user"].(map[string]any); code != 200 || user["totp_enabled"] != false {
		t.Fatalf("reset: %d %v", code, out)
	}

	sessionToken(t, a.srv, email, "correct horse battery")

	// Five wrong codes lock the factor, the right one is refused after.
	key, _ := totp.Generate(totp.GenerateOpts{Issuer: "PkgYard", AccountName: "lock"})
	sealed, _ := rt.Crypto.Encrypt(key.Secret())
	locked := &usermodel.User{ID: ids.New(), Email: "lock-" + ids.New()[:8] + "@example.com", PasswordHash: hash, Role: usermodel.RoleMember}
	must(t, st.User.Put(ctx, locked))
	must(t, st.User.SetTOTP(ctx, locked.ID, sealed, true))
	_, _, set = a.send("POST", "/app/api/auth/login", "", nil, map[string]string{"email": locked.Email, "password": "correct horse battery"})
	pend := map[string]string{auth.PendingCookie: set[auth.PendingCookie]}
	for range 5 {
		a.send("POST", "/app/api/auth/2fa", "", pend, map[string]string{"code": "000000"})
	}

	right, _ := totp.GenerateCode(key.Secret(), time.Now())
	if code, _, _ := a.send("POST", "/app/api/auth/2fa", "", pend, map[string]string{"code": right}); code != http.StatusUnauthorized {
		t.Fatalf("a right code passed a locked factor: %d", code)
	}
}

// A console session and a CLI token each last their own setting from when they were made.
func TestSessionLifetimes(t *testing.T) {
	db, st := dbtest.Open(t)
	defer func() { _ = db.Close() }()

	cfg := &env.Config{}
	cfg.Auth.JWTSecret = "test-secret-test-secret-test-secret-0"
	cfg.Auth.ConsoleSessionTTL, cfg.Auth.CLISessionTTL = time.Hour, 7*24*time.Hour
	cfg.RateLimit.LoginPerMinute = 1000
	rt := &env.Runtime{Config: cfg, Log: slog.New(slog.DiscardHandler), Store: st, Crypto: crypto.New("at-rest-key-at-rest-key-at-rest-key-0")}
	a := authClient{t: t, srv: server.New(rt)}

	hash, _ := auth.HashPassword("correct horse battery")
	u := &usermodel.User{ID: ids.New(), Email: "ttl-" + ids.New()[:8] + "@example.com", PasswordHash: hash, Role: usermodel.RoleMember}
	must(t, st.User.Put(t.Context(), u))

	near := func(at string, want time.Duration) bool {
		got, err := time.Parse(time.RFC3339Nano, at)

		return err == nil && got.Sub(time.Now().Add(want)).Abs() < time.Minute
	}

	code, out, set := a.send("POST", "/app/api/auth/login", "", nil, map[string]string{"email": u.Email, "password": "correct horse battery"})
	if at, _ := out["expires_at"].(string); code != 200 || !near(at, time.Hour) {
		t.Fatalf("console session: %d %v", code, out)
	}

	code, out, _ = a.send("POST", "/app/api/auth/cli-token", "", map[string]string{auth.CookieName: set[auth.CookieName]}, nil)
	if at, _ := out["expires_at"].(string); code != 200 || !near(at, 7*24*time.Hour) {
		t.Fatalf("CLI token: %d %v", code, out)
	}

	// A CLI token mints no successor, only the console does.
	if code, out = a.call("POST", "/app/api/auth/cli-token", out["token"].(string), nil); code != 403 {
		t.Fatalf("CLI token from a bearer token: %d %v", code, out)
	}
}

// An administrator changes another account's password in the user list, never its own: the account page asks for the
// current one first.
func TestAdminOwnPassword(t *testing.T) {
	db, st := dbtest.Open(t)
	defer func() { _ = db.Close() }()

	cfg := &env.Config{}
	cfg.Auth.JWTSecret = "test-secret-test-secret-test-secret-0"
	cfg.Auth.ConsoleSessionTTL, cfg.Auth.CLISessionTTL = time.Hour, time.Hour
	cfg.RateLimit.LoginPerMinute = 1000
	rt := &env.Runtime{Config: cfg, Log: slog.New(slog.DiscardHandler), Store: st, Crypto: crypto.New("at-rest-key-at-rest-key-at-rest-key-0")}
	a := authClient{t: t, srv: server.New(rt)}

	hash, _ := auth.HashPassword("correct horse battery")
	admin := &usermodel.User{ID: ids.New(), Email: "self-" + ids.New()[:8] + "@example.com", PasswordHash: hash, Role: usermodel.RoleAdmin}
	other := &usermodel.User{ID: ids.New(), Email: "other-" + ids.New()[:8] + "@example.com", PasswordHash: hash, Role: usermodel.RoleMember}
	must(t, st.User.Put(t.Context(), admin))
	must(t, st.User.Put(t.Context(), other))
	tok := sessionToken(t, a.srv, admin.Email, "correct horse battery")

	if code, out := a.call("PATCH", "/api/v1/users/"+admin.ID, tok, map[string]any{"password": "another long password"}); code != http.StatusConflict {
		t.Fatalf("own password through the user list: %d %v", code, out)
	}

	sessionToken(t, a.srv, admin.Email, "correct horse battery")

	if code, out := a.call("PATCH", "/api/v1/users/"+other.ID, tok, map[string]any{"password": "another long password"}); code != 200 {
		t.Fatalf("another account's password: %d %v", code, out)
	}

	sessionToken(t, a.srv, other.Email, "another long password")
}
