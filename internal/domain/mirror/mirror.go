// Package mirror serves a repository format from an upstream: a path the repository has no file for is fetched,
// kept in the blob store with the upstream's headers, and served from there. A file that never changes is kept for
// good, one that changes is asked for again once it is older than the upstream's TTL, with its ETag, and served as it
// is while the upstream does not answer. What the client gets is the upstream's bytes and headers, as a client that
// checks them (Bundler appends to /versions with a Range and checks its digest) needs.
package mirror

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/blob"
	"github.com/yousysadmin/pkgyard/internal/core/env"
	"github.com/yousysadmin/pkgyard/internal/core/metrics"
	"github.com/yousysadmin/pkgyard/internal/core/response"
	"github.com/yousysadmin/pkgyard/internal/core/safehttp"
	mirrormodel "github.com/yousysadmin/pkgyard/internal/models/mirror"
)

// missingFor is how long an upstream's 404 is remembered, so a client asking again does not ask the upstream again.
const missingFor = time.Minute

// staleWait is how long a client with a cached copy waits for the upstream to confirm or replace it.
const staleWait = 5 * time.Second

// Requests counts what a mirror answered with: a fresh copy (hit), a fetch (miss), a copy the upstream confirmed
// (revalidated), a copy served because the upstream did not answer (stale), or nothing (error).
var Requests = metrics.NewCounter("pkgyard_mirror_requests_total", "Mirror requests, by how they were answered.",
	"result")

// Policy is what a format's mirror passes on: the paths a client may ask for, those that never change, the TTL of
// the others when the upstream has none set, and the upstream headers a client is answered with. Request is what
// a cached path is asked of the upstream as: its path there, escaped, and headers of its own.
type Policy interface {
	Allowed(path string) bool
	Immutable(path string) bool
	DefaultTTL() time.Duration
	Headers() []string
	Request(path string) (upstreamPath string, headers map[string]string)
}

// Verifier is a policy whose paths may name the digest of what they hold: an answer of another digest is refused
// before anything is cached, never kept to be refused again on every request.
type Verifier interface {
	// Digest is what a path names, the zero one for a path that names none.
	Digest(path string) Digest
}

// policies are the formats a repository may mirror.
var policies = map[string]Policy{"gem": gemPolicy{}, "npm": npmPolicy{}, "pypi": pypiPolicy{}, "oci": &ociPolicy{},
	"apt": osPolicy{"apt"}, "rpm": osPolicy{"rpm"}, "arch": osPolicy{"arch"}, "apk": osPolicy{"apk"}}

// Formats are the formats that may have an upstream.
func Formats() []string { return []string{"gem", "npm", "pypi", "oci", "apt", "rpm", "arch", "apk"} }

// Fetcher is a policy that sends its requests itself: an upstream with a sign-in flow of its own, or redirects to
// follow. password is the upstream's, opened.
type Fetcher interface {
	Fetch(ctx context.Context, client *http.Client, up *mirrormodel.Upstream, req *http.Request,
		password string) (*http.Response, error)
}

// PolicyOf is a format's policy, false for a format that is not mirrored.
func PolicyOf(format string) (Policy, bool) {
	p, ok := policies[format]

	return p, ok
}

// Mirror fetches and serves upstream files. One per server, shared by every request.
type Mirror struct {
	rt      *env.Runtime
	clients *safehttp.Pool

	mu      sync.Mutex
	fetches map[string]*fetch
}

// fetch is one request to an upstream that every client asking for the same path waits for.
type fetch struct {
	done   chan struct{}
	entry  *mirrormodel.Entry
	result string
	err    error
}

// New builds a mirror whose upstream requests refuse a private address unless mirror.allow_private, through the
// proxy each upstream picked of outbound.proxies.
func New(rt *env.Runtime) *Mirror {
	proxies, _ := rt.Config.Outbound.NamedProxies()

	return &Mirror{rt: rt, clients: safehttp.NewPool(safehttp.Options{
		Timeout: rt.Config.Mirror.UpstreamTimeout, Total: rt.Config.Mirror.DownloadTimeout,
		AllowPrivate: rt.Config.Mirror.AllowPrivate},
		proxies), fetches: map[string]*fetch{}}
}

// Serve answers a GET or HEAD of path in a format mirrored from up, cache control as the repository's visibility
// says (public lets shared caches keep it).
func (m *Mirror) Serve(c fiber.Ctx, up *mirrormodel.Upstream, path string, public bool) error {
	policy, ok := PolicyOf(up.Format)
	if !ok || !policy.Allowed(path) {
		return response.NotFound(c, "not found")
	}

	return m.ServeFrom(c, up, path, public, nil)
}

// Target is the URL a cached path is fetched from when the upstream's own index names it, a file on another host
// for one, with the digest the index gives it, asked for only when the path is fetched. ErrNotListed when the index
// has no such file.
type Target func(ctx context.Context) (string, Digest, error)

// ErrNotListed is a file the upstream's index does not name, answered as a 404.
var ErrNotListed = errors.New("the upstream does not list it")

// ServeFrom answers path as Serve does, fetched from where target says when it is not cached. A nil target is the
// policy's path under the upstream.
func (m *Mirror) ServeFrom(c fiber.Ctx, up *mirrormodel.Upstream, path string, public bool, target Target) error {
	e, err := m.GetFrom(c.Context(), up, path, target)
	if errors.Is(err, ErrNotListed) {
		return response.NotFound(c, "not found")
	}

	if errors.Is(err, ErrUpstream) {
		return response.Coded(c, fiber.StatusBadGateway, m.Failed(path, err))
	}

	if err != nil {
		return response.Internal(c, err)
	}

	return m.Answer(c, e, public)
}

// ErrUpstream is a path the upstream did not answer for and nothing is cached of.
var ErrUpstream = errors.New("the upstream did not answer")

// Failed is what a client is told of a fetch from the upstream that failed: the kind of failure alone. The upstream's
// address and what the transport said are logged, an address may carry a token.
func (m *Mirror) Failed(path string, err error) string {
	if m.rt != nil {
		m.rt.Log.Warn("mirror upstream failed", "path", path, "err", err)
	}

	for _, kind := range []error{ErrNotVerified, ErrMismatch} {
		if errors.Is(err, kind) {
			return kind.Error()
		}
	}

	return ErrUpstream.Error()
}

// Get is what a path is: the cached entry while fresh, else the upstream's answer, else the stale entry while the
// upstream fails. An upstream's 404 is an entry too, of that status. A path the policy does not allow is
// ErrNotListed.
func (m *Mirror) Get(ctx context.Context, up *mirrormodel.Upstream, path string) (*mirrormodel.Entry, error) {
	return m.GetFrom(ctx, up, path, nil)
}

// GetFrom is Get of a path fetched from where target says, the policy's path under the upstream for a nil one.
func (m *Mirror) GetFrom(ctx context.Context, up *mirrormodel.Upstream, path string,
	target Target,
) (*mirrormodel.Entry, error) {
	policy, ok := PolicyOf(up.Format)
	if !ok {
		return nil, fmt.Errorf("%s is not mirrored", up.Format)
	}

	if !policy.Allowed(path) {
		return nil, ErrNotListed
	}

	now := time.Now().UTC()
	cached, err := m.rt.Store.Mirror.Entry(ctx, up.RepoID, up.Format, path)
	if err != nil {
		return nil, err
	}

	if cached != nil && cached.Fresh(now) {
		Requests.Add("hit")
		m.touch(cached, now)

		return cached, nil
	}

	// A client holding nothing waits for the upstream. One with a copy waits staleWait, then is served the copy while
	// the fetch goes on for the next client: a slow upstream never outlasts a client's own timeout.
	wait := ctx
	if cached != nil && cached.Status == http.StatusOK {
		var cancel context.CancelFunc
		wait, cancel = context.WithTimeout(ctx, staleWait)
		defer cancel()
	}

	fresh, result, err := m.refresh(wait, up, policy, path, cached, target)
	if errors.Is(err, ErrNotListed) {
		return nil, err
	}

	if err != nil {
		if cached != nil && cached.Status == http.StatusOK {
			Requests.Add("stale")
			msg := "mirror upstream failed, served what was cached"
			if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
				msg = "mirror upstream slow, served what was cached"
			}

			m.rt.Log.Warn(msg, "format", up.Format, "path", path, "err", err)

			return cached, nil
		}

		Requests.Add("error")

		return nil, fmt.Errorf("%w: %w", ErrUpstream, err)
	}

	Requests.Add(result)

	return fresh, nil
}

// Fetch asks the upstream for path now, whatever is cached and however fresh, conditionally when a copy is kept, and
// answers what it stored. A failure is ErrUpstream, nothing served stale: the caller wanted the upstream's answer.
func (m *Mirror) Fetch(ctx context.Context, up *mirrormodel.Upstream, path string) (*mirrormodel.Entry, error) {
	policy, ok := PolicyOf(up.Format)
	if !ok {
		return nil, fmt.Errorf("%s is not mirrored", up.Format)
	}

	if !policy.Allowed(path) {
		return nil, ErrNotListed
	}

	cached, err := m.rt.Store.Mirror.Entry(ctx, up.RepoID, up.Format, path)
	if err != nil {
		return nil, err
	}

	fresh, result, err := m.refresh(ctx, up, policy, path, cached, nil)
	if err != nil {
		Requests.Add("error")

		return nil, fmt.Errorf("%w: %w", ErrUpstream, err)
	}

	Requests.Add(result)

	return fresh, nil
}

// Read gets a path through the cache and reads it whole up to max, ErrNotListed when the upstream has no such file.
func (m *Mirror) Read(ctx context.Context, up *mirrormodel.Upstream, p string, max int64) (*mirrormodel.Entry,
	[]byte, error,
) {
	return m.read(ctx, m.Get, up, p, max)
}

// ReadFresh is Read of the upstream's answer now, as Fetch gets it, a failure never served stale.
func (m *Mirror) ReadFresh(ctx context.Context, up *mirrormodel.Upstream, p string, max int64) (*mirrormodel.Entry,
	[]byte, error,
) {
	return m.read(ctx, m.Fetch, up, p, max)
}

// getter is Get or Fetch.
type getter func(ctx context.Context, up *mirrormodel.Upstream, path string) (*mirrormodel.Entry, error)

// read is Read through get.
func (m *Mirror) read(ctx context.Context, get getter, up *mirrormodel.Upstream, p string, max int64) (
	*mirrormodel.Entry, []byte, error,
) {
	e, err := get(ctx, up, p)
	if err != nil {
		return nil, nil, err
	}

	if e.Status != http.StatusOK {
		return nil, nil, fmt.Errorf("%w: %s", ErrNotListed, p)
	}

	body, err := readEntry(ctx, m.rt, e, max)
	if err != nil {
		m.forget(ctx, e, err)

		return nil, nil, fmt.Errorf("%w: %s is lost from the store: %w", ErrUpstream, p, err)
	}

	return e, body, nil
}

// Forward sends a request the upstream answers afresh each time, search and audit, never cached, through the
// upstream's proxy and its address guard. pathAndQuery is under the upstream's address. The caller closes the body.
func (m *Mirror) Forward(ctx context.Context, up *mirrormodel.Upstream, method, pathAndQuery string, body io.Reader,
	headers map[string]string,
) (*http.Response, error) {
	client, err := m.clients.Client(up.Proxy)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(up.URL, "/")+"/"+pathAndQuery, body)
	if err != nil {
		return nil, err
	}

	req.Header.Set("User-Agent", "pkgyard-mirror")
	for k, v := range headers {
		if v != "" {
			req.Header.Set(k, v)
		}
	}

	password, err := m.password(up)
	if err != nil {
		return nil, err
	}

	authorize(req, up, password)

	return client.Do(req)
}

// Alias keeps a cached entry under path too, the same blob and headers, as a file kept for good: a manifest fetched by
// a tag is then served by its digest, which is how containerd asks for it next. A path that holds it already is left.
func (m *Mirror) Alias(ctx context.Context, up *mirrormodel.Upstream, e *mirrormodel.Entry, path string) error {
	kept, err := m.rt.Store.Mirror.Entry(ctx, up.RepoID, up.Format, path)
	if err != nil {
		return err
	}

	if kept != nil && kept.Status == http.StatusOK && kept.BlobHash == e.BlobHash {
		return nil
	}

	now := time.Now().UTC()
	alias := &mirrormodel.Entry{RepoID: up.RepoID, Format: up.Format, Path: path, Status: http.StatusOK,
		BlobHash: e.BlobHash, Size: e.Size, Headers: e.Headers, Immutable: true, FetchedAt: now, ExpiresAt: now,
		LastAccessAt: now}

	return m.rt.Store.Mirror.PutEntry(ctx, alias, up.URL)
}

// Open streams a cached entry's body.
func (m *Mirror) Open(ctx context.Context, e *mirrormodel.Entry) (io.ReadCloser, error) {
	rc, _, err := m.rt.Blob.Open(ctx, e.BlobHash)
	if err != nil {
		m.forget(ctx, e, err)
	}

	return rc, err
}

// errFetchAborted is what the clients waiting for a fetch get when it ended without an answer.
var errFetchAborted = errors.New("the fetch ended without an answer")

// refresh asks the upstream for path once, however many clients ask at the same time. It answers the entry stored
// and whether it was fetched (miss) or confirmed (revalidated). The fetch runs on its own, so a client stops waiting
// when ctx ends while the fetch goes on for the others, the entry it gets is shared and never changed.
func (m *Mirror) refresh(ctx context.Context, up *mirrormodel.Upstream, policy Policy, path string,
	cached *mirrormodel.Entry, target Target,
) (*mirrormodel.Entry, string, error) {
	// The URL is in the key: a request after a change of upstream never joins a fetch from the old one.
	key := up.RepoID + "\x00" + up.Format + "\x00" + up.URL + "\x00" + path
	m.mu.Lock()
	f, joined := m.fetches[key]
	if !joined {
		f = &fetch{done: make(chan struct{}), err: errFetchAborted}
		m.fetches[key] = f
		// The fetch changes its own copy of the cached entry, the caller may serve the one it read.
		if cached != nil {
			own := *cached
			cached = &own
		}

		go m.run(key, f, up, policy, path, cached, target)
	}
	m.mu.Unlock()

	select {
	case <-f.done:
		if joined {
			return f.entry, "hit", f.err
		}

		return f.entry, f.result, f.err
	case <-ctx.Done():
		return nil, "", ctx.Err()
	}
}

// run is one fetch of refresh, bounded by the upstream's time, or the download's for a file kept for good.
func (m *Mirror) run(key string, f *fetch, up *mirrormodel.Upstream, policy Policy, path string,
	cached *mirrormodel.Entry, target Target,
) {
	defer func() {
		m.mu.Lock()
		delete(m.fetches, key)
		m.mu.Unlock()
		close(f.done)
	}()

	limit := m.rt.Config.Mirror.UpstreamTimeout
	if d := m.rt.Config.Mirror.DownloadTimeout; d > 0 && policy.Immutable(path) {
		limit = d
	}

	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()

	f.entry, f.result, f.err = m.get(ctx, up, policy, path, cached, target)
}

// get asks the upstream for path, conditionally when a copy is cached, and stores what it answers.
func (m *Mirror) get(ctx context.Context, up *mirrormodel.Upstream, policy Policy, path string,
	cached *mirrormodel.Entry, from Target,
) (*mirrormodel.Entry, string, error) {
	upstreamPath, extra := policy.Request(path)
	target := strings.TrimRight(up.URL, "/") + "/" + upstreamPath
	var want Digest
	if v, ok := policy.(Verifier); ok {
		want = v.Digest(path)
	}

	if from != nil {
		var err error
		if target, want, err = from(ctx); err != nil {
			return nil, "", err
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, "", err
	}

	for k, v := range extra {
		req.Header.Set(k, v)
	}

	// The upstream's bytes as they are, so a digest it sends is of what is served.
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("User-Agent", "pkgyard-mirror")
	if cached != nil && cached.Status == http.StatusOK {
		if etag := cached.Headers["ETag"]; etag != "" {
			req.Header.Set("If-None-Match", etag)
		} else if lm := cached.Headers["Last-Modified"]; lm != "" {
			req.Header.Set("If-Modified-Since", lm)
		}
	}

	client, err := m.clients.Client(up.Proxy)
	if err != nil {
		return nil, "", err
	}

	password, err := m.password(up)
	if err != nil {
		return nil, "", err
	}

	if _, own := policy.(signsIn); !own {
		authorize(req, up, password)
	}

	var resp *http.Response
	if f, ok := policy.(Fetcher); ok {
		resp, err = f.Fetch(ctx, client, up, req, password)
	} else {
		resp, err = client.Do(req)
	}

	if err != nil {
		return nil, "", err
	}

	defer func() { _ = resp.Body.Close() }()

	now := time.Now().UTC()
	ttl := up.MetadataTTL
	if ttl <= 0 {
		ttl = policy.DefaultTTL()
	}

	switch {
	case resp.StatusCode == http.StatusNotModified && cached != nil:
		cached.FetchedAt, cached.ExpiresAt, cached.LastAccessAt = now, now.Add(ttl), now

		return cached, "revalidated", m.rt.Store.Mirror.PutEntry(ctx, cached, up.URL)
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		e := &mirrormodel.Entry{RepoID: up.RepoID, Format: up.Format, Path: path, Status: http.StatusNotFound,
			FetchedAt: now, ExpiresAt: now.Add(missingFor), LastAccessAt: now}

		return e, "miss", m.rt.Store.Mirror.PutEntry(ctx, e, up.URL)
	case resp.StatusCode != http.StatusOK:
		return nil, "", fmt.Errorf("%s answered %d", target, resp.StatusCode)
	}

	limit := m.rt.Config.Limits.UploadBytes()
	body := io.LimitReader(resp.Body, limit+1)
	sum := want.hasher()
	if sum != nil {
		body = io.TeeReader(body, sum)
	}

	hash, size, err := m.rt.Blob.Put(ctx, body)
	if err != nil {
		return nil, "", err
	}

	if size > limit {
		return nil, "", fmt.Errorf("%s is larger than limits.upload", target)
	}

	if sum != nil && hex.EncodeToString(sum.Sum(nil)) != want.Hex {
		return nil, "", fmt.Errorf("%w: %s is not %s:%s", ErrMismatch, target, want.Algo, want.Hex)
	}

	headers := map[string]string{}
	for _, h := range policy.Headers() {
		if v := resp.Header.Get(h); v != "" {
			headers[h] = v
		}
	}

	e := &mirrormodel.Entry{RepoID: up.RepoID, Format: up.Format, Path: path, Status: http.StatusOK, BlobHash: hash,
		Size: size, Headers: headers, Immutable: policy.Immutable(path), FetchedAt: now, ExpiresAt: now.Add(ttl),
		LastAccessAt: now}

	return e, "miss", m.rt.Store.Mirror.PutEntry(ctx, e, up.URL)
}

// SameOrigin reports the same scheme, host and port, the default port named or not.
func SameOrigin(a, b *url.URL) bool {
	port := func(u *url.URL) string {
		if p := u.Port(); p != "" {
			return p
		}

		if strings.EqualFold(u.Scheme, "https") {
			return "443"
		}

		return "80"
	}

	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Hostname(), b.Hostname()) && port(a) == port(b)
}

// signsIn is a policy that signs in to its upstream itself, by the registry's own flow.
type signsIn interface{ signsIn() }

// authorize puts the upstream's credential on a request to the upstream's own origin: basic with a user, a bearer
// token with a password alone, as npm's _authToken is sent. A file listed on another host never gets it.
func authorize(req *http.Request, up *mirrormodel.Upstream, password string) {
	if up.Username == "" && password == "" {
		return
	}

	base, err := url.Parse(up.URL)
	if err != nil || !SameOrigin(base, req.URL) {
		return
	}

	if up.Username != "" {
		req.SetBasicAuth(up.Username, password)

		return
	}

	req.Header.Set("Authorization", "Bearer "+password)
}

// password is the upstream's password opened, empty for none.
func (m *Mirror) password(up *mirrormodel.Upstream) (string, error) {
	if up.Password == "" {
		return "", nil
	}

	p, err := m.rt.Crypto.Decrypt(up.Password)
	if err != nil {
		return "", fmt.Errorf("the upstream's password: %w", err)
	}

	return p, nil
}

// Answer writes a cached entry: its headers, a 304 to a client holding it, a 206 to a range, a redirect to the
// bucket for a file that never changes, or the whole body.
func (m *Mirror) Answer(c fiber.Ctx, e *mirrormodel.Entry, public bool) error {
	if e.Status != http.StatusOK {
		return response.NotFound(c, "not found")
	}

	// A header the caller set wins over the upstream's, a digest worked out of the bytes served among them.
	for k, v := range e.Headers {
		if !strings.EqualFold(k, fiber.HeaderContentType) && len(c.Response().Header.Peek(k)) > 0 {
			continue
		}

		c.Set(k, v)
	}

	// The upstream's type is passed on when it is data a client reads, never one a browser would run on this
	// origin: an upstream may be anybody's.
	if !inertType(e.Headers["Content-Type"]) {
		c.Set(fiber.HeaderContentType, fiber.MIMEOctetStream)
	}

	c.Set(fiber.HeaderAcceptRanges, "bytes")
	c.Set(fiber.HeaderCacheControl, response.CacheControl(public, e.Immutable))

	if etag := e.Headers["ETag"]; etag != "" && strings.Contains(c.Get(fiber.HeaderIfNoneMatch), etag) {
		return c.SendStatus(fiber.StatusNotModified)
	}

	offset, length, ranged, ok := ParseRange(c.Get(fiber.HeaderRange), e.Size)
	if !ok {
		c.Set(fiber.HeaderContentRange, fmt.Sprintf("bytes */%d", e.Size))

		return c.SendStatus(fiber.StatusRequestedRangeNotSatisfiable)
	}

	if c.Method() == fiber.MethodHead {
		return response.Head(c, e.Size)
	}

	if !ranged {
		if target := m.presigned(c, e); target != "" {
			return c.Redirect().Status(fiber.StatusFound).To(target)
		}

		body, n, err := m.rt.Blob.Open(c.Context(), e.BlobHash)
		if err != nil {
			return m.lost(c, e, err)
		}

		return c.SendStream(body, int(n))
	}

	body, err := blob.OpenRange(c.Context(), m.rt.Blob, e.BlobHash, offset, length)
	if err != nil {
		return m.lost(c, e, err)
	}

	c.Status(fiber.StatusPartialContent)
	c.Set(fiber.HeaderContentRange, fmt.Sprintf("bytes %d-%d/%d", offset, offset+length-1, e.Size))

	return c.SendStream(body, int(length))
}

// inertTypes are the media types a mirror passes on as the upstream gave them, data no browser runs.
var inertTypes = []string{"application/octet-stream", "application/json", "text/plain", "application/gzip",
	"application/x-gzip", "application/x-xz", "application/x-bzip2", "application/zstd", "application/x-tar",
	"application/x-debian-package", "application/x-rpm", "application/vnd.npm.install-v1+json",
	"application/vnd.pypi.simple.v1+json", "application/vnd.oci.", "application/vnd.docker."}

// inertType reports whether a media type is one a mirror passes on, its parameters aside.
func inertType(ctype string) bool {
	base, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(ctype)), ";")
	base = strings.TrimSpace(base)
	if base == "" || strings.Contains(base, "html") || strings.Contains(base, "xml") ||
		strings.Contains(base, "script") {
		return false
	}

	for _, t := range inertTypes {
		if base == t || (strings.HasSuffix(t, ".") && strings.HasPrefix(base, t)) {
			return true
		}
	}

	return false
}

// forget makes the next request fetch an entry again when err says its blob is gone. Its validators go too: asked
// with them the upstream would answer that nothing changed, and the lost file would never come back. The entry may be
// shared by the clients of one fetch, a copy is changed.
func (m *Mirror) forget(ctx context.Context, e *mirrormodel.Entry, err error) {
	if !errors.Is(err, blob.ErrNotFound) {
		return
	}

	gone := *e
	gone.ExpiresAt, gone.Immutable, gone.Headers = time.Time{}, false, nil
	if err := m.rt.Store.Mirror.PutEntry(ctx, &gone, ""); err != nil {
		m.rt.Log.Warn("a lost cached file not forgotten", "format", e.Format, "path", e.Path, "err", err)
	}
}

// lost answers an entry whose blob is gone, forgotten so the next request fetches it again.
func (m *Mirror) lost(c fiber.Ctx, e *mirrormodel.Entry, err error) error {
	if errors.Is(err, blob.ErrNotFound) {
		m.forget(c.Context(), e, err)

		return response.Coded(c, fiber.StatusServiceUnavailable, "the cached file is gone, ask again")
	}

	return response.Internal(c, err)
}

// presigned is the bucket URL a file that never changes is read from, empty to stream it.
func (m *Mirror) presigned(c fiber.Ctx, e *mirrormodel.Entry) string {
	s3 := m.rt.Config.Storage.S3
	signer, ok := m.rt.Blob.(blob.Presigner)
	if !e.Immutable || !ok || !s3.Redirect {
		return ""
	}

	target, err := signer.PresignGet(c.Context(), e.BlobHash, s3.RedirectTTL)
	if err != nil {
		return ""
	}

	return target
}

// touch records the read, outside the request: a slow write never holds a client.
func (m *Mirror) touch(e *mirrormodel.Entry, now time.Time) {
	if now.Sub(e.LastAccessAt) < touchEvery {
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		_ = m.rt.Store.Mirror.Touch(ctx, e.RepoID, e.Format, e.Path, now)
	}()
}

// ParseRange reads one "bytes=" range of a body of size. ranged is false for no range, or a form it does not serve,
// which is answered whole. ok is false for a range past the end.
func ParseRange(header string, size int64) (offset, length int64, ranged, ok bool) {
	spec, found := strings.CutPrefix(header, "bytes=")
	if !found || strings.Contains(spec, ",") {
		return 0, size, false, true
	}

	first, last, _ := strings.Cut(spec, "-")
	switch {
	case first == "" && last != "":
		n, err := strconv.ParseInt(last, 10, 64)
		if err != nil || n <= 0 {
			return 0, size, false, true
		}

		n = min(n, size)

		return size - n, n, true, size > 0
	case first != "":
		start, err := strconv.ParseInt(first, 10, 64)
		if err != nil || start < 0 {
			return 0, size, false, true
		}

		if start >= size {
			return 0, 0, true, false
		}

		end := size - 1
		if last != "" {
			e, err := strconv.ParseInt(last, 10, 64)
			if err != nil || e < start {
				return 0, size, false, true
			}

			end = min(e, size-1)
		}

		return start, end - start + 1, true, true
	}

	return 0, size, false, true
}
