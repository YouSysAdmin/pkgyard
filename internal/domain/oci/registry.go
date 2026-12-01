// Package oci serves an OCI registry, the distribution API docker, podman, containerd, crane, oras and helm speak, at
// the server's /v2/. An image is named <project>/<repository>/<path>: the repository is the unit of access, any path
// inside it an image of its own, pushed as it comes. Blobs are kept in the blob store under their digest, shared by
// every repository holding them, each read through a repository it is linked to.
package oci

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/env"
	"github.com/yousysadmin/pkgyard/internal/core/response"
	"github.com/yousysadmin/pkgyard/internal/domain"
	"github.com/yousysadmin/pkgyard/internal/domain/mirror"
	mirrormodel "github.com/yousysadmin/pkgyard/internal/models/mirror"
	repomodel "github.com/yousysadmin/pkgyard/internal/models/repo"
)

// Format is the packages' format in events.
const Format = "oci"

// The media types of the manifests a registry takes.
const (
	MediaOCIManifest    = "application/vnd.oci.image.manifest.v1+json"
	MediaOCIIndex       = "application/vnd.oci.image.index.v1+json"
	MediaDockerManifest = "application/vnd.docker.distribution.manifest.v2+json"
	MediaDockerList     = "application/vnd.docker.distribution.manifest.list.v2+json"
)

// manifestLimit bounds a manifest's body.
const manifestLimit = 4 << 20

var (
	component = regexp.MustCompile(`^[a-z0-9]+((\.|_|__|-+)[a-z0-9]+)*$`)
	tagName   = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9._-]{0,127}$`)
	digestRe  = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
)

// The kinds of request under a name.
const (
	KindManifest  = "manifests"
	KindBlob      = "blobs"
	KindUpload    = "uploads"
	KindTags      = "tags"
	KindReferrers = "referrers"
)

// Path is a request under /v2/ taken apart: the name's project, repository and image path, what is asked for and
// its reference, a tag, a digest or an upload's id.
type Path struct {
	Name    string
	Project string
	Repo    string
	Image   string
	Kind    string
	Ref     string
}

// ParsePath reads the path after /v2/, false for one that is not the API's or names nothing valid.
func ParsePath(p string) (Path, bool) {
	var out Path
	if name, ok := strings.CutSuffix(p, "/tags/list"); ok {
		out.Name, out.Kind = name, KindTags
	} else {
		// The upload marker first, it begins as a blob's does.
		for _, m := range []struct{ sep, kind string }{{"/blobs/uploads", KindUpload}, {"/manifests/", KindManifest},
			{"/blobs/", KindBlob}, {"/referrers/", KindReferrers}} {
			if name, ref, found := strings.CutLast(p, m.sep); found {
				out.Name, out.Kind, out.Ref = name, m.kind, ref
				if m.kind == KindUpload {
					out.Ref = strings.TrimPrefix(ref, "/")
				}

				break
			}
		}
	}

	if out.Kind == "" {
		return out, false
	}

	parts := strings.Split(out.Name, "/")
	if len(parts) < 2 || strings.Contains(out.Ref, "/") {
		return out, false
	}

	for _, c := range parts {
		if !component.MatchString(c) {
			return out, false
		}
	}

	out.Project, out.Repo, out.Image = parts[0], parts[1], strings.Join(parts[2:], "/")

	return out, true
}

// Access resolves the request's caller: who it is, nil for no credential or a refused one, and whether it may read
// the repository, or with write push to it.
type Access func(need domain.Need) (*domain.RequestContext, bool, error)

// Mount reports the repository a blob may be mounted from, by its name, when the caller reads it, "" otherwise.
type Mount func(name string) (repoID string, err error)

// Request is one registry request: the repository, what the path names and how the caller is checked.
type Request struct {
	Repo   *repomodel.Repo
	Path   Path
	Access Access
	Mount  Mount

	// Upstream is the registry the repository mirrors, nil for one that holds what is pushed to it.
	Upstream *mirrormodel.Upstream
}

// Handler serves the registry API.
type Handler struct {
	Runtime *env.Runtime
	Mirror  *mirror.Mirror
}

// Handle answers a request under a name of an OCI repository, read access already checked for a read.
func (h *Handler) Handle(c fiber.Ctx, req Request) error {
	if req.Upstream != nil && h.Mirror != nil {
		return h.mirrored(c, req)
	}

	method := c.Method()
	switch req.Path.Kind {
	case KindTags:
		if method == fiber.MethodGet {
			return h.tags(c, req)
		}
	case KindReferrers:
		if method == fiber.MethodGet {
			return h.referrers(c, req)
		}
	case KindManifest:
		switch method {
		case fiber.MethodGet, fiber.MethodHead:
			return h.getManifest(c, req)
		case fiber.MethodPut:
			return h.putManifest(c, req)
		case fiber.MethodDelete:
			return h.deleteManifest(c, req)
		}
	case KindBlob:
		switch method {
		case fiber.MethodGet, fiber.MethodHead:
			return h.getBlob(c, req)
		case fiber.MethodDelete:
			return h.deleteBlob(c, req)
		}
	case KindUpload:
		return h.upload(c, req)
	}

	return Fail(c, fiber.StatusMethodNotAllowed, "UNSUPPORTED", "the operation is not supported")
}

// Fail answers the registry's error body, which clients print, and returns response.ErrWritten as every refusal does.
func Fail(c fiber.Ctx, status int, code, message string) error {
	type entry struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}

	body, err := response.Marshal(struct {
		Errors []entry `json:"errors"`
	}{[]entry{{code, message}}})
	if err != nil {
		return err
	}

	c.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
	if err := c.Status(status).Send(body); err != nil {
		return err
	}

	return response.ErrWritten
}

// The token flow docker, containerd and podman follow: a 401 names a realm, the client asks it for a token, with
// basic credentials when it has some, and sends that token as a bearer. The access token is the credential, so the
// realm answers it back as the bearer. A client without credentials gets Anonymous, which reads public repositories.
const (
	Anonymous = "pkgyard-anonymous"
	realmKey  = "oci.realm"
)

// SetRealm is where the token endpoint is, named in every challenge of the request.
func SetRealm(c fiber.Ctx, realm string) { c.Locals(realmKey, realm) }

// Unauthorized asks for credentials.
func Unauthorized(c fiber.Ctx) error {
	realm, _ := c.Locals(realmKey).(string)
	c.Set(fiber.HeaderWWWAuthenticate, fmt.Sprintf(`Bearer realm=%q,service="pkgyard"`, realm))

	return Fail(c, fiber.StatusUnauthorized, "UNAUTHORIZED", "authentication required, an access token as the password")
}

// writer checks the caller may push to the repository, answering the refusal when not.
func (h *Handler) writer(c fiber.Ctx, req Request) (*domain.RequestContext, error) {
	return h.allowed(c, req, domain.NeedWrite)
}

// deleter checks the caller may delete from the repository, answering the refusal when not.
func (h *Handler) deleter(c fiber.Ctx, req Request) (*domain.RequestContext, error) {
	return h.allowed(c, req, domain.NeedDelete)
}

// allowed checks the caller has what the request needs of the repository.
func (h *Handler) allowed(c fiber.Ctx, req Request, need domain.Need) (*domain.RequestContext, error) {
	rc, ok, err := req.Access(need)
	if err != nil {
		return nil, err
	}

	if rc == nil {
		return nil, Unauthorized(c)
	}

	if !ok {
		if need == domain.NeedDelete {
			return nil, Fail(c, fiber.StatusForbidden, "DENIED", "the credential may not delete from this repository")
		}

		return nil, Fail(c, fiber.StatusForbidden, "DENIED", "the credential may not push to this repository")
	}

	return rc, nil
}

// digestHex is a digest's hex, false for one that is not sha256.
func digestHex(d string) (string, bool) {
	if !digestRe.MatchString(d) {
		return "", false
	}

	return strings.TrimPrefix(d, "sha256:"), true
}

// head answers a HEAD with the length of what a GET would send, and no body.
func head(c fiber.Ctx, size int64) error {
	c.Status(fiber.StatusOK)
	c.Response().SkipBody = true
	c.Response().Header.SetContentLength(int(size))

	return nil
}

// prefix is where the name's paths are.
func prefix(req Request) string { return "/v2/" + req.Path.Name }

func cacheControl(r *repomodel.Repo, immutable bool) string {
	scope := "private"
	if r.Visibility == repomodel.Public {
		scope = "public"
	}

	if immutable {
		return scope + ", max-age=31536000, immutable"
	}

	return scope + ", no-cache"
}
