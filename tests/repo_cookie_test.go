package tests

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/yousysadmin/pkgyard/internal/core/blob"
	"github.com/yousysadmin/pkgyard/internal/database/dbtest"
	"github.com/yousysadmin/pkgyard/internal/domain/auth"
	"github.com/yousysadmin/pkgyard/internal/models/permission"
	"github.com/yousysadmin/pkgyard/internal/server"
)

// The console's session cookie reaches a repository as it reaches the API: a write from another site, a sibling
// subdomain's page the cookie goes with, is refused, one from the console's own origin goes through.
func TestRepoWriteByCookieFromAnotherSite(t *testing.T) {
	_, st := dbtest.Open(t)
	rt := testRuntime(st)
	store, err := blob.NewFS(t.TempDir())
	must(t, err)
	rt.Blob = store
	srv := server.New(rt)
	a := projectClient{t: t, srv: srv}
	p := newProject(t, st, "cookie")
	tok := member(t, st, a, p, permission.All)

	if code, out := a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "images", "type": "oci"}); code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}

	upload := func(site string) int {
		t.Helper()
		req := httptest.NewRequest("POST", "/v2/"+p.Name+"/images/app/blobs/uploads/", nil)
		req.Header.Set("Cookie", auth.SessionCookie(rt.Config)+"="+tok)
		req.Header.Set("Sec-Fetch-Site", site)
		resp, err := srv.App().Test(req)
		must(t, err)
		_ = resp.Body.Close()

		return resp.StatusCode
	}

	for _, site := range []string{"same-site", "cross-site"} {
		if code := upload(site); code != http.StatusUnauthorized {
			t.Errorf("a %s write by cookie: %d", site, code)
		}
	}

	if code := upload("same-origin"); code != http.StatusAccepted {
		t.Errorf("a same-origin write by cookie: %d", code)
	}
}
