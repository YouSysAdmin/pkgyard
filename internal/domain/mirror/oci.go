package mirror

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/yousysadmin/pkgyard/internal/core/response"
	mirrormodel "github.com/yousysadmin/pkgyard/internal/models/mirror"
)

// ociPolicy mirrors an OCI registry, its address the registry's root as https://registry-1.docker.io. Three kinds of
// cached path: manifests/<image>/<reference> for a manifest by tag or digest, blobs/<image>/<digest> for a layer or a
// config, tags/<image> for the tag list. The image is the upstream's name, library/ added for Docker Hub's own.
type ociPolicy struct {
	mu     sync.Mutex
	tokens map[string]ociToken
}

type ociToken struct {
	value   string
	expires time.Time
}

// OCIManifestTypes are the manifests a mirror asks an upstream for.
const OCIManifestTypes = "application/vnd.oci.image.index.v1+json, application/vnd.oci.image.manifest.v1+json, " +
	"application/vnd.docker.distribution.manifest.list.v2+json, application/vnd.docker.distribution.manifest.v2+json"

var (
	ociImage  = regexp.MustCompile(`^[a-z0-9]+((\.|_|__|-+)[a-z0-9]+)*(/[a-z0-9]+((\.|_|__|-+)[a-z0-9]+)*)*$`)
	ociRef    = regexp.MustCompile(`^([a-zA-Z0-9_][a-zA-Z0-9._-]{0,127}|sha256:[a-f0-9]{64})$`)
	ociDigest = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
)

// ociSplit cuts a cached path into its kind, the image and the reference.
func ociSplit(path string) (kind, image, ref string, ok bool) {
	kind, rest, found := strings.Cut(path, "/")
	if !found {
		return "", "", "", false
	}

	switch kind {
	case "tags":
		return kind, rest, "", ociImage.MatchString(rest)
	case "manifests", "blobs":
		var found bool
		image, ref, found = strings.CutLast(rest, "/")
		if !found || image == "" {
			return "", "", "", false
		}

		valid := ociRef
		if kind == "blobs" {
			valid = ociDigest
		}

		return kind, image, ref, ociImage.MatchString(image) && valid.MatchString(ref)
	}

	return "", "", "", false
}

func (*ociPolicy) signsIn() {}

// Allowed takes the manifests, blobs and tag lists of a valid image name.
func (*ociPolicy) Allowed(path string) bool {
	_, _, _, ok := ociSplit(path)

	return ok
}

// Immutable is a blob, or a manifest by its digest.
func (*ociPolicy) Immutable(path string) bool {
	kind, _, ref, _ := ociSplit(path)

	return kind == "blobs" || (kind == "manifests" && strings.HasPrefix(ref, "sha256:"))
}

// Digest is the hex of a blob, or of a manifest asked for by its digest.
func (*ociPolicy) Digest(path string) Digest {
	kind, _, ref, ok := ociSplit(path)
	if !ok || kind == "tags" {
		return Digest{}
	}

	sum, _ := strings.CutPrefix(ref, "sha256:")

	return NewDigest("sha256", sum)
}

// DefaultTTL is ten minutes: a tag moved upstream reaches the mirror's clients within it, and a registry that counts
// pulls, Docker Hub, is asked for a tag that often at most.
func (*ociPolicy) DefaultTTL() time.Duration { return 10 * time.Minute }

// Headers are the manifest's type and the ETag a tag is asked for again with. The digest is the registry
// handler's, worked out of the bytes kept.
func (*ociPolicy) Headers() []string {
	return []string{"Content-Type", "ETag"}
}

// Request asks for each by the registry API's path, a manifest of any type the mirror serves.
func (*ociPolicy) Request(path string) (string, map[string]string) {
	kind, image, ref, _ := ociSplit(path)
	switch kind {
	case "manifests":
		return "v2/" + image + "/manifests/" + ref, map[string]string{"Accept": OCIManifestTypes}
	case "blobs":
		return "v2/" + image + "/blobs/" + ref, nil
	}

	return "v2/" + image + "/tags/list?n=" + tagPage, map[string]string{"Accept": "application/json"}
}

// maxRedirects bounds the redirects a file is followed through, to https or to a CDN.
const maxRedirects = 5

const (
	// tagPage is how many tags a page is asked for with, the most registries give. Many give fewer.
	tagPage = "1000"

	// maxTagPages and maxTagBytes bound a tag list read page by page, one past them is refused rather than cut.
	maxTagPages = 1000
	maxTagBytes = 16 << 20
)

// nextLink is the address of the next page in a Link header.
var nextLink = regexp.MustCompile(`<([^>]*)>\s*;[^,]*\brel="?next\b`)

// Fetch sends a request as send does, a tag list read to its last page.
func (p *ociPolicy) Fetch(ctx context.Context, client *http.Client, up *mirrormodel.Upstream, req *http.Request,
	password string,
) (*http.Response, error) {
	if !strings.HasSuffix(req.URL.Path, "/tags/list") {
		return p.send(ctx, client, up, req, password)
	}

	return p.allTags(ctx, client, up, req, password)
}

// allTags reads a tag list and the pages its Link headers name, and answers them as one list. A registry pages it
// whether asked to or not, ghcr.io and quay.io a hundred tags at a time, so the first page alone would
// pass for all of it. No validator is sent or kept: an ETag is of one page.
func (p *ociPolicy) allTags(ctx context.Context, client *http.Client, up *mirrormodel.Upstream, req *http.Request,
	password string,
) (*http.Response, error) {
	first := req.URL
	tags, left := []string{}, int64(maxTagBytes)
	for range maxTagPages {
		req.Header.Del("If-None-Match")
		req.Header.Del("If-Modified-Since")
		resp, err := p.send(ctx, client, up, req, password)
		if err != nil {
			return nil, err
		}

		// A registry that refuses the page size is asked for pages of its own.
		if resp.StatusCode == http.StatusBadRequest && req.URL == first && first.RawQuery != "" {
			_ = resp.Body.Close()
			req = req.Clone(ctx)
			req.URL.RawQuery = ""
			first = req.URL

			continue
		}

		if resp.StatusCode != http.StatusOK {
			// The first page's status is the list's, a later one's would tell of a page: a 404 there is no missing image.
			if req.URL == first {
				return resp, nil
			}

			_ = resp.Body.Close()

			return nil, fmt.Errorf("a page of the tag list, %s, answered %d", req.URL.Redacted(), resp.StatusCode)
		}

		raw, err := io.ReadAll(io.LimitReader(resp.Body, left+1))
		_ = resp.Body.Close()
		if err != nil {
			return nil, err
		}

		if left -= int64(len(raw)); left < 0 {
			return nil, fmt.Errorf("the tag list is larger than %d bytes", maxTagBytes)
		}

		var page struct {
			Tags []string `json:"tags"`
		}
		if err := response.Unmarshal(raw, &page); err != nil {
			return nil, fmt.Errorf("the tag list: %w", err)
		}

		tags = append(tags, page.Tags...)
		next := nextLink.FindStringSubmatch(strings.Join(resp.Header.Values("Link"), ", "))
		if next == nil {
			return tagsAnswer(resp, tags)
		}

		target, err := req.URL.Parse(next[1])
		if err != nil {
			return nil, fmt.Errorf("the tag list's next page: %w", err)
		}

		if !SameOrigin(target, first) {
			return nil, fmt.Errorf("the tag list's next page is on another host, %s", target.Host)
		}

		// The credential is send's to put on, a kept token may have been renewed since.
		req = req.Clone(ctx)
		req.URL, req.Host = target, ""
		req.Header.Del("Authorization")
	}

	return nil, fmt.Errorf("the tag list has more than %d pages", maxTagPages)
}

// tagsAnswer is resp, the last page's, with the whole list for its body.
func tagsAnswer(resp *http.Response, tags []string) (*http.Response, error) {
	body, err := response.Marshal(map[string][]string{"tags": tags})
	if err != nil {
		return nil, err
	}

	resp.Header.Del("ETag")
	resp.Body, resp.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))

	return resp, nil
}

// send sends a request the way a registry wants it: with the token its realm gives for the image, asked for when
// the registry answers 401 and kept while it lasts, or its user and password when it asks for basic, and through the
// redirects to where a blob is kept. password is the upstream's, opened.
func (p *ociPolicy) send(ctx context.Context, client *http.Client, up *mirrormodel.Upstream, req *http.Request,
	password string,
) (*http.Response, error) {
	image := strings.TrimPrefix(req.URL.Path, "/v2/")
	for _, sep := range []string{"/manifests/", "/blobs/", "/tags/list"} {
		if before, _, ok := strings.CutLast(image, sep); ok && before != "" {
			image = before

			break
		}
	}

	scope := "repository:" + image + ":pull"
	// The sealed password is in the key, so a token of credentials since changed is never used.
	key := up.RepoID + "\x00" + up.URL + "\x00" + up.Username + "\x00" + up.Password + "\x00" + scope
	if tok := p.token(key); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}

	resp, err := followRedirects(ctx, client, req)
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		return resp, err
	}

	challenge := resp.Header.Get("WWW-Authenticate")
	_ = resp.Body.Close()
	scheme, params := parseChallenge(challenge)
	retry := req.Clone(ctx)
	switch scheme {
	case "bearer":
		tok, err := p.fetchToken(ctx, client, req.URL, params, scope, up.Username, password)
		if err != nil {
			return nil, err
		}

		p.keep(key, tok)
		retry.Header.Set("Authorization", "Bearer "+tok.value)
	case "basic":
		if up.Username == "" {
			return nil, errors.New("the registry asks for credentials, the upstream has none")
		}

		retry.SetBasicAuth(up.Username, password)
	default:
		return nil, fmt.Errorf("the registry answered 401 with %q", challenge)
	}

	return followRedirects(ctx, client, retry)
}

// followRedirects sends req, then follows the redirects it is answered with, the credential kept for its own host
// alone. The client follows none itself, so every target is checked by its guard.
func followRedirects(ctx context.Context, client *http.Client, req *http.Request) (*http.Response, error) {
	resp, err := client.Do(req)
	for hops := 0; err == nil && isRedirect(resp.StatusCode); hops++ {
		location := resp.Header.Get("Location")
		_ = resp.Body.Close()
		if hops == maxRedirects || location == "" {
			return nil, fmt.Errorf("%s: too many redirects, or one without a Location", req.URL.Redacted())
		}

		target, perr := req.URL.Parse(location)
		if perr != nil {
			return nil, perr
		}

		next, perr := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
		if perr != nil {
			return nil, perr
		}

		for _, h := range []string{"Accept", "Accept-Encoding", "User-Agent", "If-None-Match", "If-Modified-Since"} {
			if v := req.Header.Get(h); v != "" {
				next.Header.Set(h, v)
			}
		}

		// The credential follows to the same host and scheme only, never down to plain http.
		if target.Host == req.URL.Host && target.Scheme == req.URL.Scheme {
			next.Header.Set("Authorization", req.Header.Get("Authorization"))
		}

		req = next
		resp, err = client.Do(req)
	}

	return resp, err
}

func isRedirect(status int) bool {
	switch status {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect,
		http.StatusPermanentRedirect:
		return true
	}

	return false
}

// fetchToken asks a registry's realm for a token of scope, signed in when the upstream has a user. The
// credentials go to an https realm, or to a plain http one on the host of a plain http registry, never in clear text
// to another host.
func (p *ociPolicy) fetchToken(ctx context.Context, client *http.Client, origin *url.URL, params map[string]string,
	scope, user, password string,
) (ociToken, error) {
	realm, err := url.Parse(params["realm"])
	if err != nil || (realm.Scheme != "https" && realm.Scheme != "http") {
		return ociToken{}, fmt.Errorf("the registry names no realm to ask a token of: %q", params["realm"])
	}

	if user != "" && realm.Scheme != "https" && (origin.Scheme != "http" || realm.Hostname() != origin.Hostname()) {
		return ociToken{}, fmt.Errorf("the registry names a plain http realm on another host, %s, "+
			"the credentials are not sent there", realm.Host)
	}

	q := realm.Query()
	if s := params["service"]; s != "" {
		q.Set("service", s)
	}

	q.Set("scope", scope)
	realm.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, realm.String(), nil)
	if err != nil {
		return ociToken{}, err
	}

	req.Header.Set("User-Agent", "pkgyard-mirror")
	if user != "" {
		req.SetBasicAuth(user, password)
	}

	resp, err := client.Do(req)
	if err != nil {
		return ociToken{}, err
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return ociToken{}, fmt.Errorf("the registry's realm answered %d for %s", resp.StatusCode, scope)
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return ociToken{}, err
	}

	var body struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := response.Unmarshal(raw, &body); err != nil {
		return ociToken{}, fmt.Errorf("the registry's realm: %w", err)
	}

	tok := cmp.Or(body.Token, body.AccessToken)
	if tok == "" {
		return ociToken{}, errors.New("the registry's realm answered no token")
	}

	// A token is used a little less long than it lasts, 60s when the realm does not say.
	life := time.Duration(max(body.ExpiresIn, 60)) * time.Second

	return ociToken{value: tok, expires: time.Now().Add(life - 10*time.Second)}, nil
}

func (p *ociPolicy) token(key string) string {
	p.mu.Lock()
	defer p.mu.Unlock()

	t, ok := p.tokens[key]
	if !ok || time.Now().After(t.expires) {
		delete(p.tokens, key)

		return ""
	}

	return t.value
}

// keep stores a token, dropping those expired, so the cache holds what is in use.
func (p *ociPolicy) keep(key string, t ociToken) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.tokens == nil {
		p.tokens = map[string]ociToken{}
	}

	now := time.Now()
	maps.DeleteFunc(p.tokens, func(_ string, t ociToken) bool { return now.After(t.expires) })
	p.tokens[key] = t
}

// parseChallenge reads a WWW-Authenticate header: its scheme, lowercase, and its parameters, quoted or not.
func parseChallenge(h string) (string, map[string]string) {
	scheme, rest, _ := strings.Cut(strings.TrimSpace(h), " ")
	params := map[string]string{}
	for rest = strings.TrimSpace(rest); rest != ""; {
		name, after, found := strings.Cut(rest, "=")
		if !found {
			break
		}

		name = strings.ToLower(strings.TrimSpace(name))
		var value string
		if strings.HasPrefix(after, `"`) {
			quoted, tail, ok := strings.Cut(after[1:], `"`)
			if !ok {
				break
			}

			value, rest = quoted, tail
		} else {
			value, rest, _ = strings.Cut(after, ",")
		}

		params[name] = strings.TrimSpace(value)
		rest = strings.TrimLeft(strings.TrimSpace(rest), ",")
		rest = strings.TrimSpace(rest)
	}

	return strings.ToLower(scheme), params
}
