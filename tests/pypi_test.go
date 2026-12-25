package tests

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json/v2"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yousysadmin/pkgyard/internal/core/blob"
	"github.com/yousysadmin/pkgyard/internal/database/dbtest"
	"github.com/yousysadmin/pkgyard/internal/models/permission"
	"github.com/yousysadmin/pkgyard/internal/server"
)

// counted is a test server that counts what it was asked for.
type counted struct {
	mu    sync.Mutex
	asked map[string]int
	serve func(w http.ResponseWriter, r *http.Request)
}

func (s *counted) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.asked[r.URL.Path]++
	s.mu.Unlock()
	s.serve(w, r)
}

func (s *counted) times(path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.asked[path]
}

// twineForm is the multipart body twine upload sends for one file.
func twineForm(t *testing.T, filename string, data []byte, digest string) (io.Reader, string) {
	t.Helper()
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	for k, v := range map[string]string{":action": "file_upload", "protocol_version": "1", "name": "hello-pkgyard",
		"version": "1.0.0", "sha256_digest": digest} {
		must(t, w.WriteField(k, v))
	}

	part, err := w.CreateFormFile("content", filename)
	must(t, err)
	_, err = part.Write(data)
	must(t, err)
	must(t, w.Close())

	return &b, w.FormDataContentType()
}

// A pypi repository is an index: twine upload with a write token, a file once, the project's page as HTML and as
// JSON with the wheel's core metadata, and with an upstream every other project from it, its files fetched from the
// host its page names and served here. A project held and a private name never reach the upstream.
func TestPyPIIndex(t *testing.T) {
	_, st := dbtest.Open(t)
	rt := testRuntime(st)
	rt.Config.Mirror.UpstreamTimeout, rt.Config.Mirror.AllowPrivate = 5*time.Second, true
	store, err := blob.NewFS(t.TempDir())
	must(t, err)
	rt.Blob = store
	srv := server.New(rt)
	a := projectClient{t: t, srv: srv}
	p := newProject(t, st, "pypi")
	tok := member(t, st, a, p, permission.All)

	const sixMetadata = "Metadata-Version: 2.1\nName: six\nVersion: 1.17.0\n"

	// The files are on a host of their own, as pypi.org's are on files.pythonhosted.org.
	files := &counted{asked: map[string]int{}, serve: func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/packages/six-1.17.0-py2.py3-none-any.whl":
			_, _ = w.Write([]byte("SIX WHEEL"))
		case "/packages/six-1.17.0-py2.py3-none-any.whl.metadata":
			_, _ = w.Write([]byte(sixMetadata))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}}
	filesSrv := httptest.NewServer(files)
	defer filesSrv.Close()

	index := &counted{asked: map[string]int{}}
	index.serve = func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/simple/six/", "/simple/hello-pkgyard/", "/simple/acme-secret/":
			if !strings.Contains(r.Header.Get("Accept"), "application/vnd.pypi.simple.v1+json") {
				t.Errorf("the page was asked for as %q", r.Header.Get("Accept"))
			}

			w.Header().Set("Content-Type", "application/vnd.pypi.simple.v1+json")
			_, _ = fmt.Fprintf(w, `{"meta":{"api-version":"1.1"},"name":"six","files":[{"filename":"six-1.17.0-py2.py3-none-any.whl",
				"url":"%s/packages/six-1.17.0-py2.py3-none-any.whl","hashes":{"sha256":"%s"},"core-metadata":{"sha256":"%s"}},
				{"filename":"six-1.16.0.tar.gz","url":"%s/packages/six-1.16.0.tar.gz","hashes":{},"yanked":"old"}]}`,
				filesSrv.URL, sha256Hex([]byte("SIX WHEEL")), sha256Hex([]byte(sixMetadata)), filesSrv.URL)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}
	indexSrv := httptest.NewServer(index)
	defer indexSrv.Close()

	if code, out := a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "py", "type": "pypi",
		"upstream": indexSrv.URL + "/simple", "upstream_private": []string{"Acme_*"}}); code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}

	_, out := a.call("POST", "/api/v1/tokens", tok, p.ID, map[string]any{"name": "ci", "permission": "write"})
	writer, _ := out["secret"].(string)
	_, out = a.call("POST", "/api/v1/tokens", tok, p.ID, map[string]any{"name": "machines", "permission": "read"})
	reader, _ := out["secret"].(string)

	basic := func(token string) string {
		return "Basic " + base64.StdEncoding.EncodeToString([]byte("__token__:"+token))
	}
	base := "/r/" + p.Name + "/py/"
	call := func(method, path, auth string, body io.Reader, headers map[string]string) (int, http.Header, []byte) {
		t.Helper()
		req := httptest.NewRequest(method, base+path, body)
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}

		for k, v := range headers {
			req.Header.Set(k, v)
		}

		resp, err := srv.App().Test(req)
		must(t, err)
		defer func() { _ = resp.Body.Close() }()

		b, _ := io.ReadAll(resp.Body)

		return resp.StatusCode, resp.Header, b
	}

	wheelName := "hello_pkgyard-1.0.0-py3-none-any.whl"
	wheel, err := os.ReadFile("../internal/domain/pypi/testdata/" + wheelName)
	must(t, err)
	sdist, err := os.ReadFile("../internal/domain/pypi/testdata/hello_pkgyard-1.0.0.tar.gz")
	must(t, err)
	wheelSum := sha256.Sum256(wheel)
	upload := func(auth, filename string, data []byte, digest string) (int, []byte) {
		t.Helper()
		body, ctype := twineForm(t, filename, data, digest)
		code, _, out := call("POST", "legacy/", auth, body, map[string]string{"Content-Type": ctype})

		return code, out
	}

	if code, body := upload(basic(reader), wheelName, wheel, ""); code != http.StatusUnauthorized {
		t.Errorf("an upload with a read token: %d %s", code, body)
	}

	if code, body := upload(basic(writer), wheelName, wheel, "00"); code != http.StatusBadRequest {
		t.Errorf("an upload whose digest is not the file's: %d %s", code, body)
	}

	if code, body := upload(basic(writer), wheelName, wheel, hex.EncodeToString(wheelSum[:])); code != http.StatusOK {
		t.Fatalf("upload: %d %s", code, body)
	}

	if code, body := upload(basic(writer), wheelName, wheel, ""); code != http.StatusConflict ||
		!strings.Contains(string(body), "File already exists") {
		t.Errorf("the same file again: %d %s", code, body)
	}

	if code, body := upload(basic(writer), "hello_pkgyard-1.0.0.tar.gz", sdist, ""); code != http.StatusOK {
		t.Fatalf("the sdist: %d %s", code, body)
	}

	if code, body := upload(basic(writer), "other-1.0.0.tar.gz", sdist, ""); code != http.StatusBadRequest {
		t.Errorf("a file its metadata does not name: %d %s", code, body)
	}

	// The repository is private: nothing without a token.
	if code, _, _ := call("GET", "simple/hello-pkgyard/", "", nil, nil); code != http.StatusUnauthorized {
		t.Errorf("a page without a token: %d", code)
	}

	code, hdr, body := call("GET", "simple/hello-pkgyard/", basic(reader), nil,
		map[string]string{"Accept": "application/vnd.pypi.simple.v1+json, text/html;q=0.01"})
	var page struct {
		Name  string `json:"name"`
		Files []struct {
			Filename     string            `json:"filename"`
			URL          string            `json:"url"`
			Hashes       map[string]string `json:"hashes"`
			Requires     string            `json:"requires-python"`
			CoreMetadata map[string]string `json:"core-metadata"`
			Yanked       any               `json:"yanked"`
		} `json:"files"`
	}
	must(t, json.Unmarshal(body, &page))
	if code != http.StatusOK || hdr.Get("Content-Type") != "application/vnd.pypi.simple.v1+json" || len(page.Files) != 2 ||
		page.Files[0].Filename != wheelName || page.Files[0].Hashes["sha256"] != hex.EncodeToString(wheelSum[:]) ||
		page.Files[0].Requires != ">=3.8" || page.Files[0].CoreMetadata["sha256"] == "" ||
		!strings.HasSuffix(page.Files[0].URL, base+"files/hello-pkgyard/"+wheelName) || page.Files[1].CoreMetadata != nil {
		t.Fatalf("the page as JSON: %d %s", code, body)
	}

	code, hdr, body = call("GET", "simple/hello-pkgyard/", basic(reader), nil, nil)
	if code != http.StatusOK || !strings.HasPrefix(hdr.Get("Content-Type"), "text/html") ||
		!strings.Contains(string(body), `data-requires-python="&gt;=3.8"`) || !strings.Contains(string(body), ">"+wheelName+"</a>") {
		t.Errorf("the page as HTML: %d %s", code, body)
	}

	if code, hdr, _ := call("GET", "simple/Hello_Pkgyard/", basic(reader), nil, nil); code != http.StatusMovedPermanently ||
		!strings.HasSuffix(hdr.Get("Location"), base+"simple/hello-pkgyard/") {
		t.Errorf("a name not normalized: %d %s", code, hdr.Get("Location"))
	}

	if code, _, got := call("GET", "files/hello-pkgyard/"+wheelName, basic(reader), nil, nil); code != http.StatusOK ||
		!bytes.Equal(got, wheel) {
		t.Errorf("the wheel: %d, %d bytes", code, len(got))
	}

	code, _, meta := call("GET", "files/hello-pkgyard/"+wheelName+".metadata", basic(reader), nil, nil)
	metaSum := sha256.Sum256(meta)
	if code != http.StatusOK || hex.EncodeToString(metaSum[:]) != page.Files[0].CoreMetadata["sha256"] ||
		!strings.Contains(string(meta), "Name: hello-pkgyard") {
		t.Errorf("the core metadata: %d %s", code, meta)
	}

	if code, _, body := call("GET", "simple/", basic(reader), nil, nil); code != http.StatusOK ||
		!strings.Contains(string(body), `<a href="hello-pkgyard/">hello-pkgyard</a>`) {
		t.Errorf("the root: %d %s", code, body)
	}

	// An upstream project: its page with the files pointed here, each fetched once from the host the page names.
	code, _, body = call("GET", "simple/six/", basic(reader), nil, map[string]string{"Accept": "application/vnd.pypi.simple.v1+json"})
	page.Files = nil
	must(t, json.Unmarshal(body, &page))
	if code != http.StatusOK || len(page.Files) != 2 || !strings.HasSuffix(page.Files[0].URL, base+"files/six/six-1.17.0-py2.py3-none-any.whl") ||
		page.Files[0].CoreMetadata["sha256"] != sha256Hex([]byte(sixMetadata)) || page.Files[1].Yanked != "old" {
		t.Fatalf("an upstream page: %d %s", code, body)
	}

	for range 2 {
		if code, _, got := call("GET", "files/six/six-1.17.0-py2.py3-none-any.whl", basic(reader), nil, nil); code != http.StatusOK ||
			string(got) != "SIX WHEEL" {
			t.Errorf("an upstream file: %d %s", code, got)
		}
	}

	if code, _, got := call("GET", "files/six/six-1.17.0-py2.py3-none-any.whl.metadata", basic(reader), nil, nil); code != http.StatusOK ||
		!strings.Contains(string(got), "Name: six") {
		t.Errorf("an upstream file's metadata: %d %s", code, got)
	}

	if n := files.times("/packages/six-1.17.0-py2.py3-none-any.whl"); n != 1 {
		t.Errorf("the upstream file was fetched %d times", n)
	}

	if n := index.times("/simple/six/"); n != 1 {
		t.Errorf("the upstream page was fetched %d times", n)
	}

	// A file the page does not list is never fetched, whatever its name.
	if code, _, _ := call("GET", "files/six/six-0.1.tar.gz", basic(reader), nil, nil); code != http.StatusNotFound {
		t.Errorf("a file the page does not list: %d", code)
	}

	// A project held and a private name are not asked of the upstream.
	if code, _, _ := call("GET", "simple/acme-secret/", basic(reader), nil, nil); code != http.StatusNotFound {
		t.Errorf("a private name: %d", code)
	}

	if index.times("/simple/hello-pkgyard/") != 0 || index.times("/simple/acme-secret/") != 0 {
		t.Errorf("the upstream was asked for a held or private name: %v", index.asked)
	}

	if code, out := a.call("GET", "/api/v1/repos/py/setup", tok, p.ID, nil); code != http.StatusOK ||
		!strings.Contains(fmt.Sprint(out), "twine upload --repository-url") || !strings.Contains(fmt.Sprint(out), "simple/") {
		t.Errorf("setup: %d %v", code, out)
	}

	auth := map[string]string{"Authorization": "Bearer " + tok, server.ProjectHeader: p.ID}
	if code, _ := send(t, srv, "POST", "/api/v1/repos/py/packages", bytes.NewReader([]byte("x")), auth); code != http.StatusBadRequest {
		t.Errorf("an upload to a pypi repository through the API: %d", code)
	}

	// A file deleted is gone from the page, the others stay.
	_, out = a.call("GET", "/api/v1/repos/py/packages", tok, p.ID, nil)
	list, _ := out["packages"].([]any)
	for _, item := range list {
		if pk, _ := item.(map[string]any); pk["arch"] == "source" {
			if code, _ := a.call("DELETE", fmt.Sprintf("/api/v1/repos/py/packages/%v", pk["id"]), tok, p.ID, nil); code != http.StatusNoContent {
				t.Fatalf("delete the sdist: %d", code)
			}
		}
	}

	code, _, body = call("GET", "simple/hello-pkgyard/", basic(reader), nil, nil)
	if code != http.StatusOK || strings.Contains(string(body), ".tar.gz") || !strings.Contains(string(body), wheelName) {
		t.Errorf("the page after a delete: %d %s", code, body)
	}
}
