package tests

import (
	"bytes"
	"cmp"
	"crypto/rand"
	"encoding/base64"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/yousysadmin/pkgyard/internal/core/blob"
	"github.com/yousysadmin/pkgyard/internal/database/dbtest"
	"github.com/yousysadmin/pkgyard/internal/models/permission"
	"github.com/yousysadmin/pkgyard/internal/server"
)

// send makes a request with a raw body and the headers given, and answers the status and the body.
func send(t *testing.T, srv *server.Server, method, path string, body io.Reader, headers map[string]string) (int, []byte) {
	t.Helper()
	req := httptest.NewRequest(method, path, body)
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	res, err := srv.App().Test(req, fiber.TestConfig{Timeout: 30 * time.Second})
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = res.Body.Close() }()

	data, _ := io.ReadAll(res.Body)

	return res.StatusCode, data
}

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("../internal/pkgformat/testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}

	return data
}

func basic(token string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte("token:"+token))
}

// One repository takes a package of every format, told from the file, refuses a second copy and a file that is not
// of the format named, lists them and serves each under its format's directory: to anyone when public, with a token
// of its project when private.
func TestRepositoriesUploadAndServe(t *testing.T) {
	_, st := dbtest.Open(t)
	rt := testRuntime(st)
	store, err := blob.NewFS(t.TempDir())
	must(t, err)
	rt.Blob = store
	srv := server.New(rt)
	a := projectClient{t: t, srv: srv}

	p, other := newProject(t, st, "repos"), newProject(t, st, "other")
	tok := member(t, st, a, p, permission.All)
	reader := member(t, st, a, p, "repos:read", "packages:read")
	stranger := member(t, st, a, other, permission.All)

	cases := []struct {
		format, file, dist, path string
	}{
		{"apt", "hello.deb", "bookworm", "pool/main/h/hello-pkgyard/hello-pkgyard_1.2.3~rc1-2_amd64.deb"},
		{"rpm", "hello.rpm", "el9", "el9/x86_64/Packages/h/hello-pkgyard-1.2.3~rc1-2.x86_64.rpm"},
		{"arch", "hello.pkg.tar.zst", "", "x86_64/hello-pkgyard-1:1.2.3~rc1-2-x86_64.pkg.tar.zst"},
		{"apk", "hello.apk", "v3.20", "v3.20/main/x86_64/hello-pkgyard-1.2.3~rc1-r2.apk"},
	}
	// apk signs its index with an RSA key, the tests' default keys are Ed25519 to be quick.
	if code, body := a.raw("POST", "/api/v1/keys", tok, p.ID, map[string]any{"name": "rsa", "algorithm": "rsa4096"}); code != http.StatusCreated {
		t.Fatalf("an RSA key: %d %s", code, body)
	}

	// Signing off, so the file served is the file sent, TestRPMUploadsAreSigned covers the other way.
	code, out := a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "app", "visibility": "public",
		"sign_packages": "off", "signing_key": "rsa"})
	if code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}

	auth := map[string]string{"Authorization": "Bearer " + tok, server.ProjectHeader: p.ID}
	for i, c := range cases {
		data := fixture(t, c.file)
		// One dist for every file, as a push of several formats sends it, pacman passes over it.
		upload := "/api/v1/repos/app/packages?dist=" + cmp.Or(c.dist, "bookworm")
		code, body := send(t, srv, "POST", upload, bytes.NewReader(data), auth)
		if code != http.StatusCreated {
			t.Fatalf("%s: upload: %d %s", c.format, code, body)
		}

		var created struct {
			Package struct {
				ID     string `json:"id"`
				Name   string `json:"name"`
				Path   string `json:"path"`
				SHA256 string `json:"sha256"`
				Format string `json:"format"`
				Dist   string `json:"dist"`
			} `json:"package"`
		}
		_ = json.Unmarshal(body, &created)
		if created.Package.Path != c.path || created.Package.Name != "hello-pkgyard" || len(created.Package.SHA256) != 64 ||
			created.Package.Format != c.format || created.Package.Dist != c.dist {
			t.Errorf("%s: uploaded %s", c.format, body)
		}

		if code, body := send(t, srv, "POST", upload, bytes.NewReader(data), auth); code != http.StatusConflict {
			t.Errorf("%s: the same package twice: %d %s", c.format, code, body)
		}

		// A file is refused as a format it is not of.
		wrong := cases[(i+1)%len(cases)].file
		named := upload + "&format=" + c.format
		if code, body := send(t, srv, "POST", named, bytes.NewReader(fixture(t, wrong)), auth); code != http.StatusBadRequest {
			t.Errorf("%s: took %s: %d %s", c.format, wrong, code, body)
		}

		served := "/r/" + p.Name + "/app/" + c.format + "/" + c.path
		if code, body := send(t, srv, "GET", served, nil, nil); code != http.StatusOK || !bytes.Equal(body, data) {
			t.Errorf("%s: served: %d, %d bytes", c.format, code, len(body))
		}

		if code, body := a.call("GET", "/api/v1/repos/app/packages?format="+c.format, reader, p.ID, nil); code != http.StatusOK ||
			body["total"] != float64(1) {
			t.Errorf("%s: list: %d %v", c.format, code, body)
		}
	}

	if code, body := a.call("GET", "/api/v1/repos/app", reader, p.ID, nil); code != http.StatusOK ||
		fmt.Sprint(body["repo"].(map[string]any)["formats"]) != "[apk apt arch rpm]" {
		t.Errorf("formats: %d %v", code, body["repo"])
	}

	// A repository with an Ed25519 key takes no apk, one holding apk packages keeps an RSA key.
	_, _ = a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "plain"})
	if code, body := a.raw("PATCH", "/api/v1/repos/app", tok, p.ID, map[string]any{"signing_key": "default"}); code != http.StatusBadRequest {
		t.Errorf("an Ed25519 key for apk packages: %d %s", code, body)
	}

	if code, body := send(t, srv, "POST", "/api/v1/repos/plain/packages?dist=v3.20", bytes.NewReader(fixture(t, "hello.apk")), auth); code != http.StatusBadRequest ||
		!strings.Contains(string(body), "RSA") {
		t.Errorf("apk with an Ed25519 key: %d %s", code, body)
	}

	// A private repository asks for a token, takes its project's as a Basic password or a bearer header, and
	// answers another project's token as it answers none.
	if code, out := a.call("PATCH", "/api/v1/repos/app", tok, p.ID, map[string]any{"visibility": "private"}); code != http.StatusOK {
		t.Fatalf("private: %d %v", code, out)
	}

	served := "/r/" + p.Name + "/app/apt/" + cases[0].path
	for name, c := range map[string]struct {
		headers map[string]string
		want    int
	}{
		"none":            {nil, http.StatusUnauthorized},
		"basic":           {map[string]string{"Authorization": basic(reader)}, http.StatusOK},
		"bearer":          {map[string]string{"Authorization": "Bearer " + reader}, http.StatusOK},
		"another project": {map[string]string{"Authorization": basic(stranger)}, http.StatusUnauthorized},
		"bad token":       {map[string]string{"Authorization": basic("nope")}, http.StatusUnauthorized},
	} {
		code, _ := send(t, srv, "GET", served, nil, c.headers)
		if code != c.want {
			t.Errorf("private, %s: %d, want %d", name, code, c.want)
		}
	}

	if code, out := a.call("PATCH", "/api/v1/repos/app", tok, p.ID, map[string]any{"visibility": "public"}); code != http.StatusOK {
		t.Fatalf("public: %d %v", code, out)
	}

	if code, _ := send(t, srv, "GET", "/r/"+p.Name+"/no-such-repo/x", nil, nil); code != http.StatusUnauthorized {
		t.Errorf("an unknown repository: %d", code)
	}

	if code, _ := send(t, srv, "GET", "/r/"+p.Name+"/app/rpm/el9/../secret", nil, nil); code != http.StatusNotFound {
		t.Errorf("a parent in the path: %d", code)
	}

	// Another project's repository answers as missing on the API.
	if code, _ := a.call("GET", "/api/v1/repos/app", stranger, other.ID, nil); code != http.StatusNotFound {
		t.Errorf("another project's repository: %d", code)
	}

	// A body past what the listener buffers is streamed: an upload is spooled and parsed, refused here as no
	// package, and a JSON body that large is refused for its size.
	big := make([]byte, 6<<20)
	_, _ = rand.Read(big)
	if code, body := send(t, srv, "POST", "/api/v1/repos/app/packages?dist=el9", bytes.NewReader(big), auth); code != http.StatusBadRequest ||
		!strings.Contains(string(body), "not a package") {
		t.Errorf("a large non package: %d %s", code, body)
	}

	jsonAuth := map[string]string{"Authorization": "Bearer " + tok, server.ProjectHeader: p.ID, "Content-Type": "application/json"}
	if code, _ := send(t, srv, "PATCH", "/api/v1/repos/app", bytes.NewReader(big), jsonAuth); code != http.StatusRequestEntityTooLarge {
		t.Errorf("a large JSON body: %d", code)
	}

	// A deleted package is served no more.
	_, out = a.call("GET", "/api/v1/repos/app/packages?format=apk", tok, p.ID, nil)
	id := out["packages"].([]any)[0].(map[string]any)["id"].(string)
	if code, _ := a.raw("DELETE", "/api/v1/repos/app/packages/"+id, reader, p.ID, nil); code != http.StatusForbidden {
		t.Errorf("a delete without packages:delete: %d", code)
	}

	if code, _ := a.raw("DELETE", "/api/v1/repos/app/packages/"+id, tok, p.ID, nil); code != http.StatusNoContent {
		t.Errorf("delete: %d", code)
	}

	if code, _ := send(t, srv, "GET", "/r/"+p.Name+"/app/apk/"+cases[3].path, nil, nil); code != http.StatusNotFound {
		t.Errorf("a deleted package served: %d", code)
	}

	// A project with repositories is not deleted.
	admin := person(t, st, a, "admin", nil)
	if code, body := a.raw("DELETE", "/api/v1/projects/"+p.ID, admin, "", nil); code != http.StatusConflict {
		t.Errorf("a project with repositories: %d %s", code, body)
	}
}
