package pypi

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"
)

func read(t *testing.T, filename string) (*Dist, error) {
	t.Helper()
	data, err := os.ReadFile("testdata/" + filename)
	if err != nil {
		t.Fatal(err)
	}

	return Read(filename, bytes.NewReader(data), int64(len(data)))
}

func TestRead(t *testing.T) {
	w, err := read(t, "hello_pkgyard-1.0.0-py3-none-any.whl")
	if err != nil {
		t.Fatal(err)
	}

	if w.Name != "hello-pkgyard" || w.Project != "hello-pkgyard" || w.Version != "1.0.0" || w.Tags != "py3-none-any" ||
		w.RequiresPython != ">=3.8" || w.Summary != "A package for the pkgyard tests." ||
		!bytes.HasPrefix(w.Metadata, []byte("Metadata-Version: 2.1\n")) {
		t.Errorf("wheel = %+v", w)
	}

	s, err := read(t, "hello_pkgyard-1.0.0.tar.gz")
	if err != nil {
		t.Fatal(err)
	}

	// An sdist's metadata is not served beside it.
	if s.Name != "hello-pkgyard" || s.Version != "1.0.0" || s.Tags != "source" || s.Metadata != nil {
		t.Errorf("sdist = %+v", s)
	}

	data, _ := os.ReadFile("testdata/hello_pkgyard-1.0.0-py3-none-any.whl")
	for _, name := range []string{"other-1.0.0-py3-none-any.whl", "hello_pkgyard-2.0-py3-none-any.whl", "hello.exe",
		"../hello_pkgyard-1.0.0-py3-none-any.whl"} {
		if _, err := Read(name, bytes.NewReader(data), int64(len(data))); !errors.Is(err, ErrNotDist) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestParsePage(t *testing.T) {
	ha, hb, hc := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
	jsonPage := `{"meta":{"api-version":"1.1"},"name":"six","files":[
	  {"filename":"six-1.17.0-py2.py3-none-any.whl","url":"https://files.example.org/packages/ab/six-1.17.0-py2.py3-none-any.whl",
	   "hashes":{"sha256":"` + ha + `"},"requires-python":">=2.7","core-metadata":{"sha256":"` + hb + `"},"yanked":false},
	  {"filename":"six-1.16.0.tar.gz","url":"../../packages/six-1.16.0.tar.gz#sha256=` + hc + `","hashes":{},"yanked":"broken"},
	  {"filename":"evil","url":"file:///etc/passwd","hashes":{}}]}`
	files, err := parsePage([]byte(jsonPage), "application/vnd.pypi.simple.v1+json", "https://pypi.example.org/simple/six/")
	if err != nil {
		t.Fatal(err)
	}

	if len(files) != 2 {
		t.Fatalf("files = %+v", files)
	}

	if f := files[0]; f.SHA256 != ha || f.Metadata != hb || f.RequiresPython != ">=2.7" || f.Yanked {
		t.Errorf("first = %+v", f)
	}

	if f := files[1]; f.URL != "https://pypi.example.org/packages/six-1.16.0.tar.gz" || f.SHA256 != hc || !f.Yanked ||
		f.YankedReason != "broken" {
		t.Errorf("second = %+v", f)
	}

	htmlPage := `<!DOCTYPE html><html><body>
	<a href="https://files.example.org/six-1.17.0-py2.py3-none-any.whl#sha256=` + ha + `" data-requires-python="&gt;=2.7"
	   data-dist-info-metadata="sha256=` + hb + `">six-1.17.0-py2.py3-none-any.whl</a><br/>
	<a href="six-1.16.0.tar.gz#sha256=` + hc + `" data-yanked="">six-1.16.0.tar.gz</a>
	</body></html>`
	files, err = parsePage([]byte(htmlPage), "text/html", "https://pypi.example.org/simple/six/")
	if err != nil {
		t.Fatal(err)
	}

	if len(files) != 2 || files[0].RequiresPython != ">=2.7" || files[0].Metadata != hb ||
		files[1].URL != "https://pypi.example.org/simple/six/six-1.16.0.tar.gz" || !files[1].Yanked {
		t.Errorf("html files = %+v", files)
	}

	// What is written back reads as what was read.
	html := renderHTML("six", files)
	again, err := parsePage(html, "text/html", "https://pypi.example.org/simple/six/")
	if err != nil || len(again) != 2 || again[0].SHA256 != ha || again[0].Metadata != hb || !again[1].Yanked {
		t.Errorf("rendered html read back %+v, %v\n%s", again, err, html)
	}

	js, err := renderJSON("six", files)
	if err != nil {
		t.Fatal(err)
	}

	again, err = parsePage(js, "application/vnd.pypi.simple.v1+json", "https://pypi.example.org/simple/six/")
	if err != nil || len(again) != 2 || again[0].Metadata != hb || again[1].YankedReason != "" || !again[1].Yanked ||
		!strings.Contains(string(js), `"api-version":"1.0"`) {
		t.Errorf("rendered json read back %+v, %v\n%s", again, err, js)
	}

	// An upstream's digest is a digest or nothing: markup in it never reaches the page.
	evil := `<a href="x-1.0.tar.gz#sha256=&quot;&gt;&lt;script&gt;" data-core-metadata="sha256=&quot;&gt;&lt;script&gt;alert(1)&lt;/script&gt;">x-1.0.tar.gz</a>`
	files, err = parsePage([]byte(evil), "text/html", "https://pypi.example.org/simple/x/")
	if err != nil || len(files) != 1 || files[0].Metadata != "-" || files[0].SHA256 != "" {
		t.Fatalf("an upstream's markup: %+v %v", files, err)
	}

	if page := string(renderHTML("x", files)); strings.Contains(page, "<script") {
		t.Errorf("markup reached the page:\n%s", page)
	}
}
