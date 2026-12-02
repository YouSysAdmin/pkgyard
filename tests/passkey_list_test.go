package tests

import (
	"log/slog"
	"testing"
	"time"

	"github.com/yousysadmin/pkgyard/internal/core/crypto"
	"github.com/yousysadmin/pkgyard/internal/core/env"
	"github.com/yousysadmin/pkgyard/internal/core/ids"
	corepasskey "github.com/yousysadmin/pkgyard/internal/core/passkey"
	"github.com/yousysadmin/pkgyard/internal/database/dbtest"
	"github.com/yousysadmin/pkgyard/internal/domain/auth"
	passkeymodel "github.com/yousysadmin/pkgyard/internal/models/passkey"
	usermodel "github.com/yousysadmin/pkgyard/internal/models/user"
	"github.com/yousysadmin/pkgyard/internal/server"
)

// The account's passkey list names each passkey, never its credential.
func TestPasskeyListHidesTheCredential(t *testing.T) {
	db, st := dbtest.Open(t)
	defer func() { _ = db.Close() }()

	ctx := t.Context()
	cfg := &env.Config{}
	cfg.Auth.JWTSecret = "test-secret-test-secret-test-secret-0"
	cfg.Auth.ConsoleSessionTTL, cfg.Auth.CLISessionTTL = time.Hour, time.Hour
	cfg.RateLimit.LoginPerMinute = 1000
	rt := &env.Runtime{Config: cfg, Log: slog.New(slog.DiscardHandler), Store: st, Crypto: crypto.New("at-rest-key-at-rest-key-at-rest-key-0")}
	a := authClient{t: t, srv: server.New(rt)}

	email := "fingerprint-" + ids.New()[:8] + "@example.com"
	hash, _ := auth.HashPassword("correct horse battery")
	u := &usermodel.User{ID: ids.New(), Email: email, PasswordHash: hash, Role: usermodel.RoleMember}
	must(t, st.User.Put(ctx, u))
	tok := sessionToken(t, a.srv, email, "correct horse battery")

	cose := []byte("cose public key bytes")
	stored, err := corepasskey.EncodeCredential(&corepasskey.Credential{ID: []byte("cred-raw"), PublicKey: cose})
	if err != nil {
		t.Fatal(err)
	}

	pk := &passkeymodel.Passkey{
		ID: ids.New(), UserID: u.ID, CredentialID: "Y3JlZC1yYXc", Name: "Laptop", Credential: stored, CreatedAt: time.Now(),
	}
	if added, err := st.Passkey.Add(ctx, pk, 10, nil); err != nil || !added {
		t.Fatalf("add passkey: %v %v", added, err)
	}

	code, out := a.call("GET", "/app/api/auth/passkeys", tok, nil)
	if code != 200 {
		t.Fatalf("list: %d %v", code, out)
	}

	list, _ := out["passkeys"].([]any)
	if len(list) != 1 {
		t.Fatalf("passkeys %v", out)
	}

	row, _ := list[0].(map[string]any)
	if row["name"] != "Laptop" || row["credential_id"] != "Y3JlZC1yYXc" || row["credential"] != nil {
		t.Fatalf("row %v", row)
	}
}
