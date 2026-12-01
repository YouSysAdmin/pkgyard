package oidc

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Sign-ins that come while a discovery runs share it: one round trip to the issuer, and each of them its answer.
func TestDiscoveryIsSharedByThoseWhoWait(t *testing.T) {
	for _, down := range []bool{false, true} {
		var hits atomic.Int32
		var srv *httptest.Server
		srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			hits.Add(1)
			time.Sleep(200 * time.Millisecond)
			if down {
				http.Error(w, "down", http.StatusServiceUnavailable)

				return
			}

			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"issuer":%q,"authorization_endpoint":%q,"token_endpoint":%q,"jwks_uri":%q}`,
				srv.URL, srv.URL+"/auth", srv.URL+"/token", srv.URL+"/keys")
		}))

		p := New(Config{Issuer: srv.URL, ClientID: "pkgyard"})
		var failed atomic.Int32
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				if _, _, err := p.discover(t.Context()); err != nil {
					failed.Add(1)
				}
			})
		}

		wg.Wait()
		srv.Close()

		want := int32(0)
		if down {
			want = 8
		}

		if hits.Load() != 1 || failed.Load() != want {
			t.Errorf("issuer down=%v: %d round trips and %d refused, want 1 and %d", down, hits.Load(), failed.Load(), want)
		}
	}
}
