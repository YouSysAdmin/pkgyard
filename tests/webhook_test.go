package tests

import (
	"bytes"
	"encoding/json/v2"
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

// received is a request a test endpoint took.
type received struct {
	header http.Header
	body   []byte
}

// receiver is an endpoint that keeps what it is sent and answers status.
type receiver struct {
	mu     sync.Mutex
	got    []received
	status int
}

func (r *receiver) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	body, _ := io.ReadAll(req.Body)
	r.mu.Lock()
	defer r.mu.Unlock()

	r.got = append(r.got, received{header: req.Header.Clone(), body: body})
	w.WriteHeader(r.status)
}

func (r *receiver) take() []received {
	r.mu.Lock()
	defer r.mu.Unlock()

	out := r.got
	r.got = nil

	return out
}

// A webhook is told of the events it names, signed with its secret, tried again after a failure, and sent a
// delivery again with the event's id kept. Only a holder of webhooks:read sees it, never its secret after it is made.
func TestWebhooks(t *testing.T) {
	_, st := dbtest.Open(t)
	rt := testRuntime(st)
	rt.Config.Webhooks.AllowPrivate, rt.Config.Webhooks.Timeout = true, 5*time.Second
	store, err := blob.NewFS(t.TempDir())
	must(t, err)
	rt.Blob = store
	srv := server.New(rt)
	a := projectClient{t: t, srv: srv}
	d := webhook.Dispatch(rt)

	p := newProject(t, st, "hooks")
	tok := member(t, st, a, p, permission.All)
	reader := member(t, st, a, p, "repos:read", "packages:read")

	rcv := &receiver{status: http.StatusOK}
	endpoint := httptest.NewServer(rcv)
	defer endpoint.Close()

	code, out := a.call("POST", "/api/v1/webhooks", tok, p.ID, map[string]any{"name": "ci", "url": endpoint.URL,
		"events": []string{"package.uploaded"}})
	secret, _ := out["secret"].(string)
	if code != http.StatusCreated || !strings.HasPrefix(secret, "pkgyard_whsec_") {
		t.Fatalf("create: %d %v", code, out)
	}

	if code, _ := a.raw("POST", "/api/v1/webhooks", tok, p.ID, map[string]any{"name": "bad", "url": "ftp://x"}); code != http.StatusBadRequest {
		t.Errorf("an ftp address: %d", code)
	}

	code, body := a.raw("POST", "/api/v1/webhooks", tok, p.ID, map[string]any{"name": "bad", "url": "https://u:s3cret@example.com/"})
	if code != http.StatusBadRequest || strings.Contains(string(body), "s3cret") {
		t.Errorf("an address with credentials: %d %s", code, body)
	}

	if code, _ := a.raw("POST", "/api/v1/webhooks", tok, p.ID, map[string]any{"name": "bad", "url": endpoint.URL,
		"events": []string{"package.eaten"}}); code != http.StatusBadRequest {
		t.Errorf("an unknown event: %d", code)
	}

	// The repository made after the webhook is not an event it names, the upload is.
	_, _ = a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "stable", "visibility": "public"})
	auth := map[string]string{"Authorization": "Bearer " + tok, server.ProjectHeader: p.ID}
	if code, body := send(t, srv, "POST", "/api/v1/repos/stable/packages?dist=bookworm", bytes.NewReader(fixture(t, "hello.deb")), auth); code != http.StatusCreated {
		t.Fatalf("upload: %d %s", code, body)
	}

	if n, err := d.Once(t.Context()); err != nil || n != 1 {
		t.Fatalf("round: %d %v", n, err)
	}

	got := rcv.take()
	if len(got) != 1 {
		t.Fatalf("received %d deliveries", len(got))
	}

	h := got[0].header
	if h.Get(webhook.HeaderEvent) != "package.uploaded" || h.Get(webhook.HeaderDelivery) == "" ||
		h.Get(webhook.HeaderSignature) != webhook.Sign(secret, got[0].body) {
		t.Errorf("headers: %v", h)
	}

	var payload webhook.Payload
	must(t, json.Unmarshal(got[0].body, &payload))
	data, _ := payload.Data.(map[string]any)
	if payload.Event != "package.uploaded" || payload.Project.Name != p.Name || payload.Repo == nil ||
		payload.Repo.Name != "stable" || data["name"] != "hello-pkgyard" || data["format"] != "apt" || payload.ID == "" {
		t.Errorf("payload: %s", got[0].body)
	}

	_, out = a.call("GET", "/api/v1/webhooks/ci", tok, p.ID, nil)
	deliveries, _ := out["deliveries"].([]any)
	first, _ := deliveries[0].(map[string]any)
	if len(deliveries) != 1 || first["state"] != "delivered" || first["response_status"] != float64(200) ||
		out["secret"] != nil {
		t.Fatalf("after delivery: %v", out)
	}

	// A failing endpoint: the ping stays pending with why, to be tried later.
	rcv.status = http.StatusInternalServerError
	if code, out := a.call("POST", "/api/v1/webhooks/ci/ping", tok, p.ID, nil); code != http.StatusOK {
		t.Fatalf("ping: %d %v", code, out)
	}

	if n, _ := d.Once(t.Context()); n != 1 || len(rcv.take()) != 1 {
		t.Fatalf("the ping was not tried")
	}

	_, out = a.call("GET", "/api/v1/webhooks/ci", tok, p.ID, nil)
	ping, _ := out["deliveries"].([]any)[0].(map[string]any)
	if ping["event"] != "ping" || ping["state"] != "pending" || ping["attempts"] != float64(1) ||
		!strings.Contains(ping["last_error"].(string), "HTTP 500") {
		t.Errorf("a failed try: %v", ping)
	}

	// Not due again yet, so a round takes nothing.
	if n, _ := d.Once(t.Context()); n != 0 {
		t.Errorf("tried again at once: %d", n)
	}

	// The upload delivered again: a new delivery, the same event.
	rcv.status = http.StatusNoContent
	path := "/api/v1/webhooks/ci/deliveries/" + first["id"].(string)
	if code, out := a.call("GET", path, tok, p.ID, nil); code != http.StatusOK || out["payload"] == nil {
		t.Errorf("a delivery: %d %v", code, out)
	}

	if code, out := a.call("POST", path+"/redeliver", tok, p.ID, nil); code != http.StatusCreated {
		t.Fatalf("redeliver: %d %v", code, out)
	}

	if n, _ := d.Once(t.Context()); n != 1 {
		t.Fatalf("the delivery again was not tried")
	}

	again := rcv.take()
	var repeat webhook.Payload
	must(t, json.Unmarshal(again[0].body, &repeat))
	if repeat.ID != payload.ID || again[0].header.Get(webhook.HeaderDelivery) == h.Get(webhook.HeaderDelivery) {
		t.Errorf("delivered again: event %s, delivery %s", repeat.ID, again[0].header.Get(webhook.HeaderDelivery))
	}

	// Turned off, it is told of nothing.
	if code, _ := a.call("PATCH", "/api/v1/webhooks/ci", tok, p.ID, map[string]any{"active": false}); code != http.StatusOK {
		t.Fatalf("turn off: %d", code)
	}

	_, _ = a.raw("DELETE", "/api/v1/repos/stable/packages/"+payload.Data.(map[string]any)["id"].(string), tok, p.ID, nil)
	if n, _ := d.Once(t.Context()); n != 0 {
		t.Errorf("an off webhook was sent %d deliveries", n)
	}

	// Nor is a ping or a redelivery queued to it.
	if code, _ := a.raw("POST", "/api/v1/webhooks/ci/ping", tok, p.ID, nil); code != http.StatusConflict {
		t.Errorf("ping an off webhook: %d", code)
	}

	if code, _ := a.raw("POST", path+"/redeliver", tok, p.ID, nil); code != http.StatusConflict {
		t.Errorf("redeliver to an off webhook: %d", code)
	}

	// A new secret is answered once and signs from then on.
	_, out = a.call("PATCH", "/api/v1/webhooks/ci", tok, p.ID, map[string]any{"active": true, "rotate_secret": true})
	if s, _ := out["secret"].(string); s == "" || s == secret {
		t.Errorf("rotated secret: %v", out["secret"])
	}

	// Without webhooks:read nothing of them shows.
	if code, _ := a.raw("GET", "/api/v1/webhooks", reader, p.ID, nil); code != http.StatusForbidden {
		t.Errorf("a reader without the permission: %d", code)
	}

	if code, _ := a.raw("DELETE", "/api/v1/webhooks/ci", tok, p.ID, nil); code != http.StatusNoContent {
		t.Errorf("delete: %d", code)
	}
}
