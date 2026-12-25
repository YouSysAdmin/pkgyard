// Package npm serves an npm registry under a repository's npm directory: the packages published to it with npm
// publish, and with an upstream, every other package from it through the mirror. A name the repository holds, or one
// under a private scope of the upstream, is never asked of the upstream, so nobody publishing it there reaches the
// projects. Documents are built from the packages held, or the upstream's with its tarball URLs pointed here.
package npm

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/url"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/env"
	"github.com/yousysadmin/pkgyard/internal/core/limitio"
	"github.com/yousysadmin/pkgyard/internal/core/response"
	"github.com/yousysadmin/pkgyard/internal/domain"
	"github.com/yousysadmin/pkgyard/internal/domain/mirror"
	mirrormodel "github.com/yousysadmin/pkgyard/internal/models/mirror"
	repomodel "github.com/yousysadmin/pkgyard/internal/models/repo"
)

// documentLimit bounds an upstream's package document read into memory, the largest of npmjs are about 100 MB.
const documentLimit = 256 << 20

// Format is the directory npm is served under and the packages' format.
const Format = "npm"

// Access resolves the request's caller and reports whether it may read the repository, or with write publish to it.
type Access func(need domain.Need) (*domain.RequestContext, bool, error)

// Handler serves the npm registry API.
type Handler struct {
	Runtime *env.Runtime
	Mirror  *mirror.Mirror
}

// Request is one npm request: the repository, the path under its npm directory, the registry's address as clients
// reach it, ending in a slash, and how the caller is checked.
type Request struct {
	Repo   *repomodel.Repo
	Path   string
	Base   string
	Access Access
}

// Handle answers a request under the npm directory.
func (h *Handler) Handle(c fiber.Ctx, req Request) error {
	p, err := url.PathUnescape(req.Path)
	if err != nil {
		return notFound(c)
	}

	method := c.Method()
	switch {
	// npm ping reads, a write method is no ping, nothing for a stranger to write into the audit.
	case p == "-/ping" && (method == fiber.MethodGet || method == fiber.MethodHead):
		return c.JSON(fiber.Map{})
	case p == "-/whoami":
		return h.whoami(c, req)
	case strings.HasPrefix(p, "-/package/"):
		return h.distTags(c, req, strings.TrimPrefix(p, "-/package/"))
	case p == "-/v1/search" && method == fiber.MethodGet:
		return h.search(c, req)
	case p == "-/npm/v1/security/advisories/bulk" && method == fiber.MethodPost:
		return h.audit(c, req)
	case strings.HasPrefix(p, "-/"):
		return notFound(c)
	}

	name, rest := splitName(p)
	if !mirror.NPMName.MatchString(name) {
		return notFound(c)
	}

	switch {
	case rest == "" && method == fiber.MethodPut:
		return h.publish(c, req, name)
	case rest == "" && (method == fiber.MethodGet || method == fiber.MethodHead):
		return h.document(c, req, name)
	case strings.HasPrefix(rest, "-/") && (method == fiber.MethodGet || method == fiber.MethodHead):
		return h.tarball(c, req, name, strings.TrimPrefix(rest, "-/"))
	case strings.HasPrefix(rest, "-rev/") && method == fiber.MethodPut:
		return h.rewrite(c, req, name, strings.TrimPrefix(rest, "-rev/"))
	case strings.HasPrefix(rest, "-rev/") && method == fiber.MethodDelete:
		return h.removeAll(c, req, name, strings.TrimPrefix(rest, "-rev/"))
	case strings.HasPrefix(rest, "-/") && strings.Contains(rest, "/-rev/") && method == fiber.MethodDelete:
		file, _, _ := strings.Cut(rest, "/-rev/")

		return h.removeTarball(c, req, name, strings.TrimPrefix(file, "-/"))
	}

	return notFound(c)
}

// splitName cuts a path into the package name, @scope/name or name, and what follows it.
func splitName(p string) (name, rest string) {
	parts := strings.SplitN(p, "/", 3)
	if strings.HasPrefix(p, "@") && len(parts) >= 2 {
		name = parts[0] + "/" + parts[1]
		if len(parts) == 3 {
			rest = parts[2]
		}

		return name, rest
	}

	name, rest, _ = strings.Cut(p, "/")

	return name, rest
}

// whoami answers who the token npm holds is, how npm whoami checks it.
func (h *Handler) whoami(c fiber.Ctx, req Request) error {
	rc, ok, err := req.Access(domain.NeedRead)
	if err != nil {
		return response.Internal(c, err)
	}

	if !ok || rc == nil {
		return unauthorized(c)
	}

	return c.JSON(fiber.Map{"username": rc.User.Email})
}

// upstream is the repository's npm upstream when name may be asked of it: not a name held, not a private one.
func (h *Handler) upstream(ctx context.Context, r *repomodel.Repo, name string, held bool) (*mirrormodel.Upstream, error) {
	if held || h.Mirror == nil {
		return nil, nil
	}

	up, err := h.Runtime.Store.Mirror.Upstream(ctx, r.ID, Format)
	if err != nil || up == nil || up.IsPrivate(name) {
		return nil, err
	}

	return up, nil
}

// document answers a package's document, built from the versions held, or the upstream's with its tarball URLs
// pointed here. The abbreviated one npm install asks for is answered when asked for.
func (h *Handler) document(c fiber.Ctx, req Request, name string) error {
	ctx := c.Context()
	abbreviated := strings.Contains(c.Get(fiber.HeaderAccept), mirror.NPMAbbreviated)
	versions, err := h.Runtime.Store.Package.Named(ctx, req.Repo.ID, Format, name)
	if err != nil {
		return response.Internal(c, err)
	}

	if len(versions) > 0 {
		tags, err := h.Runtime.Store.NPM.Tags(ctx, req.Repo.ID, name)
		if err != nil {
			return response.Internal(c, err)
		}

		doc, err := packument(name, versions, tags, req.Base, abbreviated)
		if err != nil {
			return response.Internal(c, err)
		}

		return answer(c, req.Repo, doc, contentType(abbreviated))
	}

	// npm unpublish reads the document it writes back, a name not held is none of its business.
	if c.Query("write") == "true" {
		return notFound(c)
	}

	up, err := h.upstream(ctx, req.Repo, name, false)
	if err != nil {
		return response.Internal(c, err)
	}

	if up == nil {
		return notFound(c)
	}

	kind := "packument/"
	if abbreviated {
		kind = "corgi/"
	}

	e, err := h.Mirror.Get(ctx, up, kind+name)
	if errors.Is(err, mirror.ErrUpstream) {
		return response.Coded(c, fiber.StatusBadGateway, h.Mirror.Failed(kind+name, err))
	}

	if err != nil {
		return response.Internal(c, err)
	}

	if e.Status != fiber.StatusOK {
		return notFound(c)
	}

	body, err := h.Mirror.Open(ctx, e)
	if err != nil {
		return response.Internal(c, err)
	}

	defer func() { _ = body.Close() }()

	// A document is read whole to point its tarballs here, never past a size a real one reaches.
	doc, err := limitio.ReadAll(body, documentLimit)
	if err != nil {
		return response.Internal(c, err)
	}

	// The tarballs are fetched through here too, each pointed at the registry under the name npm gives it, wherever
	// the upstream keeps it: a registry as GitHub's serves them from paths of its own.
	if doc, err = pointTarballs(doc, name, req.Base); err != nil {
		return response.Coded(c, fiber.StatusBadGateway, "the upstream's document is not JSON")
	}

	return answer(c, req.Repo, doc, contentType(abbreviated))
}

// tarball answers a version's tarball: the one held, or for a name not held the upstream's through the mirror.
func (h *Handler) tarball(c fiber.Ctx, req Request, name, file string) error {
	ctx := c.Context()
	path := name + "/-/" + file
	p, err := h.Runtime.Store.Package.AtPath(ctx, req.Repo.ID, Format, path)
	if err != nil {
		return response.Internal(c, err)
	}

	if p != nil {
		body, n, err := h.Runtime.Blob.Open(ctx, p.BlobHash)
		if err != nil {
			return response.Internal(c, err)
		}

		c.Set(fiber.HeaderContentType, fiber.MIMEOctetStream)
		c.Set(fiber.HeaderCacheControl, response.CacheControl(req.Repo.Public(), true))
		c.Set(fiber.HeaderETag, `"`+p.BlobHash+`"`)

		return c.SendStream(body, int(n))
	}

	held, err := h.Runtime.Store.Package.Named(ctx, req.Repo.ID, Format, name)
	if err != nil {
		return response.Internal(c, err)
	}

	up, err := h.upstream(ctx, req.Repo, name, len(held) > 0)
	if err != nil {
		return response.Internal(c, err)
	}

	if up == nil {
		return notFound(c)
	}

	// Fetched from where the upstream's document says, on its host or another, the credential sent to its own alone.
	target := func(ctx context.Context) (string, mirror.Digest, error) {
		version, ok := versionOf(name, file)
		if !ok {
			return "", mirror.Digest{}, mirror.ErrNotListed
		}

		e, err := h.Mirror.Get(ctx, up, "corgi/"+name)
		if err != nil {
			return "", mirror.Digest{}, err
		}

		if e.Status != fiber.StatusOK {
			return "", mirror.Digest{}, mirror.ErrNotListed
		}

		body, err := h.Mirror.Open(ctx, e)
		if err != nil {
			return "", mirror.Digest{}, err
		}

		defer func() { _ = body.Close() }()

		url, digest, err := upstreamTarball(io.LimitReader(body, documentLimit), version)
		if err != nil || url == "" {
			return "", mirror.Digest{}, cmp.Or(err, mirror.ErrNotListed)
		}

		return url, digest, nil
	}

	return h.Mirror.ServeFrom(c, up, "tarball/"+path, req.Repo.Public(), target)
}

// answer writes a document with an ETag of its bytes, a 304 to a client holding them.
func answer(c fiber.Ctx, r *repomodel.Repo, doc []byte, ctype string) error {
	sum := sha256.Sum256(doc)
	etag := `"` + hex.EncodeToString(sum[:16]) + `"`
	c.Set(fiber.HeaderETag, etag)
	c.Set(fiber.HeaderCacheControl, response.CacheControl(r.Public(), false))
	c.Set(fiber.HeaderContentType, ctype)
	if strings.Contains(c.Get(fiber.HeaderIfNoneMatch), etag) {
		return c.SendStatus(fiber.StatusNotModified)
	}

	if c.Method() == fiber.MethodHead {
		return response.Head(c, int64(len(doc)))
	}

	return c.Send(doc)
}

func contentType(abbreviated bool) string {
	if abbreviated {
		return mirror.NPMAbbreviated
	}

	return fiber.MIMEApplicationJSON
}

// notFound is npm's 404, a JSON error it prints.
func notFound(c fiber.Ctx) error {
	return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "not found"})
}

func unauthorized(c fiber.Ctx) error {
	c.Set(fiber.HeaderWWWAuthenticate, `Bearer realm="pkgyard"`)

	return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "an access token is needed, " +
		"npm config set //<registry>/:_authToken <token>"})
}
