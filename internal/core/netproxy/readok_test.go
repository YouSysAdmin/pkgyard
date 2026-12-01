package netproxy

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yousysadmin/pkgyard/internal/core/limitio"
)

func TestReadOK(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/big":
			_, _ = w.Write([]byte(strings.Repeat("x", 100)))
		case "/missing":
			http.Error(w, "no such thing", http.StatusNotFound)
		default:
			_, _ = w.Write([]byte("ok"))
		}
	}))
	defer srv.Close()

	get := func(p string, limit int64) ([]byte, error) {
		req, _ := http.NewRequest(http.MethodGet, srv.URL+p, nil)

		return ReadOK(srv.Client(), req, limit)
	}

	if b, err := get("/", 10); err != nil || string(b) != "ok" {
		t.Fatalf("%q %v", b, err)
	}

	if _, err := get("/big", 10); !errors.Is(err, limitio.ErrTooLarge) {
		t.Fatalf("big: %v", err)
	}

	_, err := get("/missing", 10)
	se, ok := errors.AsType[*StatusError](err)
	if !ok || se.Code != http.StatusNotFound || !strings.HasPrefix(string(se.Body), "no such") {
		t.Fatalf("missing: %v", err)
	}
}

func TestValidURL(t *testing.T) {
	for s, want := range map[string]bool{"https://x.example": true, "http://x": true, "ftp://x": false, "x.example": false, "https://": false} {
		if ValidURL(s) != want {
			t.Errorf("ValidURL(%q) != %v", s, want)
		}
	}

	if !ValidURL("socks5://p:1080", "http", "socks5") {
		t.Error("schemes")
	}
}
