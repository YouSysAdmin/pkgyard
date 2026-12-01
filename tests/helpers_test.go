package tests

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"io"
	"log/slog"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/yousysadmin/pkgyard/internal/core/crypto"
	"github.com/yousysadmin/pkgyard/internal/core/env"
	"github.com/yousysadmin/pkgyard/internal/core/eventbus"
	"github.com/yousysadmin/pkgyard/internal/core/ids"
	"github.com/yousysadmin/pkgyard/internal/domain/auth"
	"github.com/yousysadmin/pkgyard/internal/domain/store"
	projectmodel "github.com/yousysadmin/pkgyard/internal/models/project"
	usermodel "github.com/yousysadmin/pkgyard/internal/models/user"
	"github.com/yousysadmin/pkgyard/internal/server"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// testRuntime is a Runtime over st with the secrets and limits a test server needs.
func testRuntime(st *store.Store) *env.Runtime {
	cfg := &env.Config{}
	cfg.Auth.JWTSecret = "test-secret-test-secret-test-secret-0"
	cfg.Auth.ConsoleSessionTTL, cfg.Auth.CLISessionTTL = time.Hour, time.Hour
	cfg.RateLimit.LoginPerMinute, cfg.RateLimit.ActionsPerMinute = 1000, 1000
	// Ed25519 keys are made in a moment, RSA 4096 would take seconds per repository.
	cfg.Signing.Algorithm = "ed25519"

	return &env.Runtime{Config: cfg, Log: slog.New(slog.DiscardHandler), Store: st,
		Crypto: crypto.New("at-rest-key-at-rest-key-at-rest-key-0"), Events: eventbus.New()}
}

// member adds a user to a project with a role of the given permissions and returns a session token for it.
func member(t *testing.T, st *store.Store, a projectClient, p *projectmodel.Project, perms ...string) string {
	t.Helper()
	ctx := t.Context()
	email := "member-" + ids.New()[28:] + "@example.com"
	hash, _ := auth.HashPassword("correct horse battery")
	u := &usermodel.User{ID: ids.New(), Email: email, PasswordHash: hash, Role: usermodel.RoleMember}
	must(t, st.User.Put(ctx, u))
	role := &projectmodel.Role{ID: ids.New(), ProjectID: p.ID, Name: "role-" + ids.New()[28:], Permissions: perms}
	must(t, st.Project.PutRole(ctx, role))
	must(t, st.Project.PutMember(ctx, &projectmodel.Member{ProjectID: p.ID, UserID: u.ID, RoleID: role.ID}))

	return sessionToken(t, a.srv, email, "correct horse battery")
}

type projectClient struct {
	t   *testing.T
	srv *server.Server
}

// call sends a JSON request in a project and returns the status and the decoded body.
func (a projectClient) call(method, path, token, project string, body any) (int, map[string]any) {
	a.t.Helper()
	code, raw := a.raw(method, path, token, project, body)
	out := map[string]any{}
	_ = json.Unmarshal(raw, &out)

	return code, out
}

func (a projectClient) raw(method, path, token, project string, body any) (int, []byte) {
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

	if project != "" {
		req.Header.Set(server.ProjectHeader, project)
	}

	res, err := a.srv.App().Test(req, fiber.TestConfig{Timeout: 30 * time.Second})
	if err != nil {
		a.t.Fatal(err)
	}

	defer func() { _ = res.Body.Close() }()

	data, _ := io.ReadAll(res.Body)

	return res.StatusCode, data
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)

	return hex.EncodeToString(sum[:])
}
