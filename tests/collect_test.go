package tests

import (
	"bytes"
	"net/http"
	"testing"
	"time"

	"github.com/yousysadmin/pkgyard/internal/core/blob"
	"github.com/yousysadmin/pkgyard/internal/core/ids"
	"github.com/yousysadmin/pkgyard/internal/database/dbtest"
	"github.com/yousysadmin/pkgyard/internal/domain/auth"
	"github.com/yousysadmin/pkgyard/internal/models/permission"
	usermodel "github.com/yousysadmin/pkgyard/internal/models/user"
	"github.com/yousysadmin/pkgyard/internal/server"
)

// An administrator collects the stored files nothing names at once, those within retention.blob_grace kept, a member
// may not.
func TestCollectNow(t *testing.T) {
	_, st := dbtest.Open(t)
	rt := testRuntime(st)
	rt.Config.Retention.BlobGrace = 10 * time.Minute
	store, err := blob.NewFS(t.TempDir())
	must(t, err)
	rt.Blob = store
	srv := server.New(rt)
	a := projectClient{t: t, srv: srv}
	p := newProject(t, st, "collect")
	tok := member(t, st, a, p, permission.All)

	hash, _ := auth.HashPassword("correct horse battery")
	admin := &usermodel.User{ID: ids.New(), Email: "admin-" + ids.New()[:8] + "@example.com", PasswordHash: hash,
		Role: usermodel.RoleAdmin}
	must(t, st.User.Put(t.Context(), admin))
	adminTok := sessionToken(t, srv, admin.Email, "correct horse battery")

	orphan, _, err := store.Put(t.Context(), bytes.NewReader([]byte("nothing names me")))
	must(t, err)

	if code, _ := a.call("POST", "/api/v1/system/collect", tok, p.ID, nil); code != http.StatusForbidden {
		t.Errorf("a member collects: %d", code)
	}

	// Stored a moment ago, within the grace: kept.
	code, out := a.call("POST", "/api/v1/system/collect", adminTok, "", nil)
	if code != http.StatusOK || out["deleted"] != float64(0) || out["grace_seconds"] != float64(600) {
		t.Fatalf("collect within the grace: %d %v", code, out)
	}

	rt.Config.Retention.BlobGrace = time.Nanosecond
	time.Sleep(10 * time.Millisecond)
	if code, out := a.call("POST", "/api/v1/system/collect", adminTok, "", nil); code != http.StatusOK ||
		out["deleted"] != float64(1) || out["freed"] != float64(len("nothing names me")) {
		t.Fatalf("collect: %d %v", code, out)
	}

	if _, _, err := store.Open(t.Context(), orphan); err == nil {
		t.Error("the orphan is still stored")
	}
}
