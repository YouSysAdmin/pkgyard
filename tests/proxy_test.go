package tests

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yousysadmin/pkgyard/internal/core/blob"
	"github.com/yousysadmin/pkgyard/internal/database/dbtest"
	"github.com/yousysadmin/pkgyard/internal/domain/webhook"
	"github.com/yousysadmin/pkgyard/internal/models/permission"
	"github.com/yousysadmin/pkgyard/internal/server"
)

// A repository's upstream and a webhook go out through the proxy each picked of outbound.proxies, by name, and
// directly when they picked none. A name the configuration does not have is refused.
func TestOutboundProxies(t *testing.T) {
	var mu sync.Mutex
	var asked []string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked = append(asked, r.Method+" "+r.URL.String())
		mu.Unlock()
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, "versions through the proxy\n")
		}
	}))
	defer proxy.Close()

	_, st := dbtest.Open(t)
	rt := testRuntime(st)
	rt.Config.Mirror.UpstreamTimeout, rt.Config.Webhooks.Timeout = 5*time.Second, 5*time.Second
	rt.Config.Outbound.Proxies = []string{"corp=http://" + proxy.Listener.Addr().String()}
	store, err := blob.NewFS(t.TempDir())
	must(t, err)
	rt.Blob = store
	srv := server.New(rt)
	a := projectClient{t: t, srv: srv}
	p := newProject(t, st, "proxies")
	tok := member(t, st, a, p, permission.All)

	if code, out := a.call("GET", "/api/v1/outbound/proxies", tok, p.ID, nil); code != http.StatusOK ||
		len(out["proxies"].([]any)) != 1 || out["proxies"].([]any)[0] != "corp" || strings.Contains(fmt.Sprint(out), "http://") {
		t.Errorf("the proxies offered: %d %v", code, out)
	}

	if code, _ := a.raw("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "lost", "type": "gem",
		"upstream": "http://gems.invalid", "proxy": "nope"}); code != http.StatusBadRequest {
		t.Errorf("a proxy the configuration does not name: %d", code)
	}

	for name, proxyName := range map[string]string{"via": "corp", "plain": ""} {
		if code, out := a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": name, "type": "gem",
			"visibility": "public", "upstream": "http://gems.invalid", "proxy": proxyName}); code != http.StatusCreated {
			t.Fatalf("create %s: %d %v", name, code, out)
		}
	}

	if code, body := send(t, srv, "GET", "/r/"+p.Name+"/via/versions", nil, nil); code != http.StatusOK ||
		string(body) != "versions through the proxy\n" {
		t.Errorf("through corp: %d %s", code, body)
	}

	// Directly the name does not resolve, nothing reached the proxy for it.
	if code, _ := send(t, srv, "GET", "/r/"+p.Name+"/plain/versions", nil, nil); code != http.StatusBadGateway {
		t.Errorf("directly: %d", code)
	}

	if len(asked) != 1 || asked[0] != "GET http://gems.invalid/versions" {
		t.Errorf("the proxy was asked %v", asked)
	}

	// The choice shows and changes.
	_, out := a.call("GET", "/api/v1/repos/via", tok, p.ID, nil)
	if out["upstream"].(map[string]any)["proxy"] != "corp" {
		t.Errorf("upstream: %v", out["upstream"])
	}

	if code, out := a.call("PATCH", "/api/v1/repos/via", tok, p.ID, map[string]any{"proxy": "direct"}); code != http.StatusOK ||
		out["upstream"].(map[string]any)["proxy"] != "" {
		t.Errorf("back to direct: %d %v", code, out)
	}

	if code, _ := a.raw("PATCH", "/api/v1/repos/via", tok, p.ID, map[string]any{"proxy": "nope"}); code != http.StatusBadRequest {
		t.Errorf("an unknown proxy: %d", code)
	}

	// A webhook's delivery goes through the proxy it picked.
	if code, out := a.call("POST", "/api/v1/webhooks", tok, p.ID, map[string]any{"name": "ci", "url": "http://hooks.invalid/in",
		"proxy": "corp"}); code != http.StatusCreated || out["webhook"].(map[string]any)["proxy"] != "corp" {
		t.Fatalf("webhook: %d %v", code, out)
	}

	_, _ = a.call("POST", "/api/v1/webhooks/ci/ping", tok, p.ID, nil)
	if n, err := webhook.Dispatch(rt).Once(t.Context()); err != nil || n != 1 {
		t.Fatalf("round: %d %v", n, err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(asked) != 2 || asked[1] != "POST http://hooks.invalid/in" {
		t.Errorf("the delivery: %v", asked)
	}
}
