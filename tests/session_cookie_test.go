package tests

import (
	"bytes"
	"encoding/json/v2"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/yousysadmin/pkgyard/internal/core/crypto"
	"github.com/yousysadmin/pkgyard/internal/core/env"
	"github.com/yousysadmin/pkgyard/internal/core/ids"
	"github.com/yousysadmin/pkgyard/internal/database/dbtest"
	"github.com/yousysadmin/pkgyard/internal/domain/auth"
	usermodel "github.com/yousysadmin/pkgyard/internal/models/user"
	"github.com/yousysadmin/pkgyard/internal/server"
)

// Over https the session cookie is __Host-: Secure, Path=/, no Domain, so no other host under the parent domain can
// set one beside it, and a request carrying it twice is refused. Over http the bare name keeps working.
func TestSessionCookieHostPrefix(t *testing.T) {
	db, st := dbtest.Open(t)
	defer func() { _ = db.Close() }()

	for _, tc := range []struct {
		url    string
		name   string
		other  string
		secure bool
	}{
		{"https://pkgyard.example.com", "__Host-pkgyard_session", "pkgyard_session", true},
		{"http://localhost:3000", "pkgyard_session", "__Host-pkgyard_session", false},
	} {
		t.Run(tc.url, func(t *testing.T) {
			cfg := &env.Config{}
			cfg.Server.PublicURL = tc.url
			cfg.Auth.JWTSecret = "test-secret-test-secret-test-secret-0"
			cfg.Auth.ConsoleSessionTTL, cfg.Auth.CLISessionTTL = time.Hour, time.Hour
			cfg.RateLimit.LoginPerMinute = 1000
			rt := &env.Runtime{Config: cfg, Log: slog.New(slog.DiscardHandler), Store: st, Crypto: crypto.New("at-rest-key-at-rest-key-at-rest-key-0")}
			srv := server.New(rt)

			signIn := func() *http.Cookie {
				email := "cookie-" + ids.New() + "@example.com"
				hash, _ := auth.HashPassword("correct horse battery")
				must(t, st.User.Put(t.Context(), &usermodel.User{ID: ids.New(), Email: email, PasswordHash: hash, Role: usermodel.RoleMember}))
				b, _ := json.Marshal(map[string]string{"email": email, "password": "correct horse battery"})
				req := httptest.NewRequest("POST", "/app/api/auth/login", bytes.NewReader(b))
				req.Header.Set("Content-Type", "application/json")
				res, err := srv.App().Test(req)
				if err != nil {
					t.Fatal(err)
				}

				_ = res.Body.Close()
				for _, ck := range res.Cookies() {
					if ck.Name == tc.name {
						return ck
					}
				}

				t.Fatalf("login: %d, no %s in %v", res.StatusCode, tc.name, res.Cookies())

				return nil
			}

			me := func(cookie string) int {
				req := httptest.NewRequest("GET", "/app/api/auth/me", nil)
				req.Header.Set("Cookie", cookie)
				res, err := srv.App().Test(req)
				if err != nil {
					t.Fatal(err)
				}

				_ = res.Body.Close()

				return res.StatusCode
			}

			victim, attacker := signIn(), signIn()
			if victim.Secure != tc.secure || victim.Path != "/" || victim.Domain != "" || !victim.HttpOnly {
				t.Fatalf("session cookie: secure=%v path=%q domain=%q httponly=%v", victim.Secure, victim.Path, victim.Domain, victim.HttpOnly)
			}

			if code := me(tc.name + "=" + victim.Value); code != http.StatusOK {
				t.Fatalf("own cookie: %d", code)
			}

			if code := me(tc.other + "=" + victim.Value); code != http.StatusUnauthorized {
				t.Fatalf("the name of the other scheme was accepted: %d", code)
			}

			// A planted cookie beside the real one, in either order.
			for _, header := range []string{
				tc.name + "=" + attacker.Value + "; " + tc.name + "=" + victim.Value,
				tc.name + "=" + victim.Value + "; " + tc.name + "=" + attacker.Value,
			} {
				if code := me(header); code != http.StatusUnauthorized {
					t.Fatalf("a duplicate session cookie was accepted: %d", code)
				}
			}
		})
	}
}
