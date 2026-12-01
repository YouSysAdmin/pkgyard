package webhook

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/yousysadmin/pkgyard/internal/core/env"
)

// A delivery reaches no loopback address unless allowed, the check made on the address dialled.
func TestClientRefusesPrivateAddresses(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()

	for _, url := range []string{srv.URL, "http://localhost:" + srv.URL[len("http://127.0.0.1:"):]} {
		resp, err := Client(env.WebhooksConfig{Timeout: 2 * time.Second}).Post(url, "text/plain", nil)
		if err == nil {
			_ = resp.Body.Close()
		}

		if !errors.Is(err, ErrPrivate) {
			t.Errorf("%s: %v", url, err)
		}
	}

	resp, err := Client(env.WebhooksConfig{Timeout: 2 * time.Second, AllowPrivate: true}).Post(srv.URL, "text/plain", nil)
	if err != nil {
		t.Fatal(err)
	}

	_ = resp.Body.Close()
}

// A redirect is answered as it came, a webhook is not sent on to another address.
func TestClientFollowsNoRedirect(t *testing.T) {
	srv := httptest.NewServer(http.RedirectHandler("http://example.com/", http.StatusFound))
	defer srv.Close()

	resp, err := Client(env.WebhooksConfig{Timeout: 2 * time.Second, AllowPrivate: true}).Post(srv.URL, "text/plain", nil)
	if err != nil || resp.StatusCode != http.StatusFound {
		t.Fatalf("%v %v", resp, err)
	}

	_ = resp.Body.Close()
}

// The signature is GitHub's shape, the one most receivers check already.
func TestSign(t *testing.T) {
	// echo -n '{"a":1}' | openssl dgst -sha256 -hmac secret
	if got := Sign("secret", []byte(`{"a":1}`)); got != "sha256=aa9e2e3575f5d7098b6caccd790888c36d5fdb63342a73bada2d6a51747a8494" {
		t.Errorf("sign = %s", got)
	}
}

func TestRetryAfter(t *testing.T) {
	for attempts, want := range map[int]time.Duration{1: 30 * time.Second, 2: time.Minute, 4: 4 * time.Minute, 7: 32 * time.Minute, 9: time.Hour} {
		if got := retryAfter(attempts); got != want {
			t.Errorf("after %d: %s, want %s", attempts, got, want)
		}
	}
}
