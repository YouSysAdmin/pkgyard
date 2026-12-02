package mirror

import (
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
func (*ociPolicy) Digest(path string) (string, bool) {
	kind, _, ref, ok := ociSplit(path)
	if !ok || kind == "tags" {
		return "", false
	}

	return strings.CutPrefix(ref, "sha256:")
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

	return "v2/" + image + "/tags/list", map[string]string{"Accept": "application/json"}
}

// maxRedirects bounds the redirects a file is followed through, to https or to a CDN.
const maxRedirects = 5

// Fetch sends a request the way a registry wants it: with the token its realm gives for the image, asked for when
// the registry answers 401 and kept while it lasts, or its user and password when it asks for basic, and through the
// redirects to where a blob is kept. password is the upstream's, opened.
func (p *ociPolicy) Fetch(ctx context.Context, client *http.Client, up *mirrormodel.Upstream, req *http.Request,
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
