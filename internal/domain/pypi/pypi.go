// Package pypi serves a Python package index at a pypi repository's root: the simple index pip and uv read (PEP 503
// as HTML, PEP 691 as JSON), the files uploaded to it with twine, and with an upstream, every other project from it
// through the mirror. A project the repository holds, or a private name, is never asked of the upstream, so nobody
// uploading it there reaches the projects. The pages are built here, an upstream's with its files pointed here.
package pypi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/env"
	"github.com/yousysadmin/pkgyard/internal/core/limitio"
	"github.com/yousysadmin/pkgyard/internal/core/response"
	"github.com/yousysadmin/pkgyard/internal/domain"
	"github.com/yousysadmin/pkgyard/internal/domain/mirror"
	"github.com/yousysadmin/pkgyard/internal/domain/store"
	mirrormodel "github.com/yousysadmin/pkgyard/internal/models/mirror"
	repomodel "github.com/yousysadmin/pkgyard/internal/models/repo"
)

// pageLimit bounds an upstream's project page read into memory, the largest of pypi.org's are tens of MB.
const pageLimit = 64 << 20

// Format is the packages' format and the upstream's.
const Format = "pypi"

// Fields of a package row: the file's name, the Python it wants, its core metadata and that metadata's SHA-256.
const (
	FieldFilename       = "filename"
	FieldProject        = "project"
	FieldRequiresPython = "requires_python"
	FieldMetadata       = "metadata"
	FieldMetadataSHA256 = "metadata_sha256"
)

// Access resolves the request's caller and reports whether it may read the repository, or with write upload to it.
type Access func(need domain.Need) (*domain.RequestContext, bool, error)

// Handler serves Python package indexes.
type Handler struct {
	Runtime *env.Runtime
	Mirror  *mirror.Mirror
}

// Request is one request to an index: the repository, the path under it, the repository's address as clients
// reach it, ending in a slash, and how the caller is checked.
type Request struct {
	Repo   *repomodel.Repo
	Path   string
	Base   string
	Access Access
}

// Handle answers a request at an index's root.
func (h *Handler) Handle(c fiber.Ctx, req Request) error {
	method := c.Method()
	read := method == fiber.MethodGet || method == fiber.MethodHead
	switch {
	case (req.Path == "legacy" || req.Path == "") && method == fiber.MethodPost:
		return h.upload(c, req)
	case !read:
		return text(c, fiber.StatusMethodNotAllowed, "an index takes twine upload to legacy/, nothing else is written")
	case req.Path == "simple":
		return h.names(c, req)
	case strings.HasPrefix(req.Path, "simple/"):
		return h.project(c, req, strings.TrimPrefix(req.Path, "simple/"))
	case strings.HasPrefix(req.Path, "files/"):
		return h.file(c, req, strings.TrimPrefix(req.Path, "files/"))
	}

	return text(c, fiber.StatusNotFound, "not found")
}

// wantsJSON is a client that takes PEP 691's JSON, pip and uv ask for it first.
func wantsJSON(c fiber.Ctx) bool { return strings.Contains(c.Get(fiber.HeaderAccept), mirror.PyPIJSON) }

// names answers the index's root, the projects held. An upstream's are not listed, pip never reads them.
func (h *Handler) names(c fiber.Ctx, req Request) error {
	if !strings.HasSuffix(c.Path(), "/") {
		return c.Redirect().Status(fiber.StatusMovedPermanently).To(req.Base + "simple/")
	}

	held, _, err := h.Runtime.Store.Package.List(c.Context(), store.PackageFilter{RepoID: req.Repo.ID, Format: Format},
		100000, 0)
	if err != nil {
		return response.Internal(c, err)
	}

	var names []string
	for _, p := range held {
		if !slices.Contains(names, p.Name) {
			names = append(names, p.Name)
		}
	}

	slices.Sort(names)
	body, err := renderNames(names, wantsJSON(c))
	if err != nil {
		return response.Internal(c, err)
	}

	return answer(c, req.Repo, body, wantsJSON(c))
}

// project answers a project's page, built from the files held, or the upstream's pointed here. A name not
// normalized, or without its slash, is sent to the one that is.
func (h *Handler) project(c fiber.Ctx, req Request, raw string) error {
	name := mirror.PyPINormalize(raw)
	if !mirror.PyPIName.MatchString(name) {
		return text(c, fiber.StatusNotFound, "not found")
	}

	if name != raw || !strings.HasSuffix(c.Path(), "/") {
		return c.Redirect().Status(fiber.StatusMovedPermanently).To(req.Base + "simple/" + name + "/")
	}

	files, err := h.files(c.Context(), req, name)
	if errors.Is(err, mirror.ErrUpstream) {
		return text(c, fiber.StatusBadGateway, err.Error())
	}

	if err != nil {
		return response.Internal(c, err)
	}

	if files == nil {
		return text(c, fiber.StatusNotFound, "not found")
	}

	if wantsJSON(c) {
		body, err := renderJSON(name, files)
		if err != nil {
			return response.Internal(c, err)
		}

		return answer(c, req.Repo, body, true)
	}

	return answer(c, req.Repo, renderHTML(name, files), false)
}

// files are a project's files as its page lists them, nil for a project neither held nor upstream: those held, or
// the upstream's, each URL pointed here.
func (h *Handler) files(ctx context.Context, req Request, name string) ([]file, error) {
	held, err := h.Runtime.Store.Package.Named(ctx, req.Repo.ID, Format, name)
	if err != nil {
		return nil, err
	}

	if len(held) > 0 {
		out := make([]file, 0, len(held))
		for _, p := range held {
			fn, _ := p.Fields[FieldFilename].(string)
			rp, _ := p.Fields[FieldRequiresPython].(string)
			meta, _ := p.Fields[FieldMetadataSHA256].(string)
			out = append(out, file{Filename: fn, URL: req.Base + p.Path, SHA256: p.BlobHash, RequiresPython: rp,
				Metadata: meta})
		}

		return out, nil
	}

	up, listed, err := h.upstreamFiles(ctx, req.Repo, name)
	if err != nil || up == nil {
		return nil, err
	}

	for i := range listed {
		listed[i].URL = req.Base + "files/" + name + "/" + listed[i].Filename
	}

	return listed, nil
}

// upstreamFiles reads a project's page from the upstream through the mirror: the files as it gives them, its own
// URLs. A nil upstream for a name not to ask of it or one it does not have.
func (h *Handler) upstreamFiles(ctx context.Context, r *repomodel.Repo, name string) (*mirrormodel.Upstream, []file,
	error,
) {
	up, err := h.upstream(ctx, r, name)
	if err != nil || up == nil {
		return nil, nil, err
	}

	e, err := h.Mirror.Get(ctx, up, "simple/"+name+"/")
	if err != nil {
		return nil, nil, err
	}

	if e.Status != fiber.StatusOK {
		return nil, nil, nil
	}

	body, err := h.Mirror.Open(ctx, e)
	if err != nil {
		return nil, nil, err
	}

	defer func() { _ = body.Close() }()

	// A page is read whole to be parsed, never past a size a real one reaches.
	page, err := limitio.ReadAll(body, pageLimit)
	if err != nil {
		return nil, nil, err
	}

	files, err := parsePage(page, e.Headers["Content-Type"], strings.TrimRight(up.URL, "/")+"/"+name+"/")
	if err != nil {
		return nil, nil, err
	}

	return up, files, nil
}

// upstream is the repository's upstream when name may be asked of it: not a private name.
func (h *Handler) upstream(ctx context.Context, r *repomodel.Repo, name string) (*mirrormodel.Upstream, error) {
	if h.Mirror == nil {
		return nil, nil
	}

	up, err := h.Runtime.Store.Mirror.Upstream(ctx, r.ID, Format)
	if err != nil || up == nil || up.IsPrivate(name) {
		return nil, err
	}

	return up, nil
}

// file answers files/<project>/<file>, or its core metadata, <file>.metadata: the one held, or for a project not
// held the upstream's, fetched from the URL its page gives.
func (h *Handler) file(c fiber.Ctx, req Request, rest string) error {
	ctx := c.Context()
	// The project is named as its page links it, normalized, so a spelling the private names miss reaches nothing.
	name, filename, ok := strings.Cut(rest, "/")
	if !ok || !mirror.PyPIName.MatchString(name) || name != mirror.PyPINormalize(name) ||
		!mirror.PyPIFile.MatchString(filename) {
		return text(c, fiber.StatusNotFound, "not found")
	}

	dist, metadata := strings.CutSuffix(filename, ".metadata")
	held, err := h.Runtime.Store.Package.Named(ctx, req.Repo.ID, Format, name)
	if err != nil {
		return response.Internal(c, err)
	}

	if len(held) > 0 {
		for _, p := range held {
			if p.Path == "files/"+name+"/"+dist {
				return h.served(c, req, p, metadata)
			}
		}

		return text(c, fiber.StatusNotFound, "not found")
	}

	up, err := h.upstream(ctx, req.Repo, name)
	if err != nil {
		return response.Internal(c, err)
	}

	if up == nil {
		return text(c, fiber.StatusNotFound, "not found")
	}

	// The URL is the one the upstream's page gives for the file, on whatever host, asked for once it is fetched.
	target := func(ctx context.Context) (string, error) {
		_, listed, err := h.upstreamFiles(ctx, req.Repo, name)
		if err != nil {
			return "", err
		}

		for _, f := range listed {
			if f.Filename != dist || (metadata && f.Metadata == "") {
				continue
			}

			if metadata {
				return f.URL + ".metadata", nil
			}

			return f.URL, nil
		}

		return "", mirror.ErrNotListed
	}

	return h.Mirror.ServeFrom(c, up, "files/"+name+"/"+filename, req.Repo.Visibility == repomodel.Public, target)
}

// served answers a file held, or its core metadata.
func (h *Handler) served(c fiber.Ctx, req Request, p *repomodel.Package, metadata bool) error {
	c.Set(fiber.HeaderCacheControl, cacheControl(req.Repo, true))
	if metadata {
		meta, _ := p.Fields[FieldMetadata].(string)
		if meta == "" {
			return text(c, fiber.StatusNotFound, "not found")
		}

		c.Set(fiber.HeaderContentType, "text/plain; charset=utf-8")

		return c.SendString(meta)
	}

	body, n, err := h.Runtime.Blob.Open(c.Context(), p.BlobHash)
	if err != nil {
		return response.Internal(c, err)
	}

	c.Set(fiber.HeaderContentType, fiber.MIMEOctetStream)
	c.Set(fiber.HeaderETag, `"`+p.BlobHash+`"`)

	return c.SendStream(body, int(n))
}

// answer writes a page with an ETag of its bytes, a 304 to a client holding them.
func answer(c fiber.Ctx, r *repomodel.Repo, body []byte, asJSON bool) error {
	sum := sha256.Sum256(body)
	etag := `"` + hex.EncodeToString(sum[:16]) + `"`
	c.Set(fiber.HeaderETag, etag)
	c.Set(fiber.HeaderCacheControl, cacheControl(r, false))
	c.Set(fiber.HeaderVary, fiber.HeaderAccept)
	if asJSON {
		c.Set(fiber.HeaderContentType, mirror.PyPIJSON)
	} else {
		c.Set(fiber.HeaderContentType, "text/html; charset=utf-8")
	}

	if strings.Contains(c.Get(fiber.HeaderIfNoneMatch), etag) {
		return c.SendStatus(fiber.StatusNotModified)
	}

	if c.Method() == fiber.MethodHead {
		return c.SendStatus(fiber.StatusOK)
	}

	return c.Send(body)
}

// cacheControl lets shared caches keep a public index's files a day, a page is asked for every time.
func cacheControl(r *repomodel.Repo, immutable bool) string {
	scope := "private"
	if r.Visibility == repomodel.Public {
		scope = "public"
	}

	if immutable {
		return scope + ", max-age=86400"
	}

	return scope + ", no-cache"
}

// text answers in plain text, also the status line's reason, which twine prints.
func text(c fiber.Ctx, status int, msg string) error {
	c.Set(fiber.HeaderContentType, "text/plain; charset=utf-8")
	if status >= 400 && !strings.ContainsAny(msg, "\r\n") {
		c.Response().Header.SetStatusMessage([]byte(msg))
	}

	return c.Status(status).SendString(msg)
}
