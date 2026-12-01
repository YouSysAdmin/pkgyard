// Package gem serves a private RubyGems source at a gem repository's root, one without an upstream: the gems pushed
// to it with gem push, and the compact index Bundler reads, built from them. A gem repository with an upstream is a
// mirror instead, served by the mirror package.
package gem

import (
	"bytes"
	"cmp"
	"crypto/md5" //nolint:gosec // the compact index names an info file by its MD5, as rubygems.org does.
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/env"
	"github.com/yousysadmin/pkgyard/internal/core/eventbus"
	"github.com/yousysadmin/pkgyard/internal/core/ids"
	"github.com/yousysadmin/pkgyard/internal/core/metrics"
	"github.com/yousysadmin/pkgyard/internal/core/response"
	"github.com/yousysadmin/pkgyard/internal/database"
	"github.com/yousysadmin/pkgyard/internal/domain"
	"github.com/yousysadmin/pkgyard/internal/domain/mirror"
	"github.com/yousysadmin/pkgyard/internal/domain/pkg"
	"github.com/yousysadmin/pkgyard/internal/jsonnum"
	repomodel "github.com/yousysadmin/pkgyard/internal/models/repo"
)

// Format is the packages' format.
const Format = "gem"

// FieldSpec is the package fields' key of the gem's spec, what its index line is written from.
const FieldSpec = "spec"

// Access resolves the request's caller and reports whether it may read the repository, or with write push to it.
type Access func(need domain.Need) (*domain.RequestContext, bool, error)

// Request is one request to a gem source: the repository, the path under it, and how the caller is checked.
type Request struct {
	Repo   *repomodel.Repo
	Path   string
	Access Access
}

// Handler serves private gem sources.
type Handler struct {
	Runtime *env.Runtime
}

// Handle answers a request at a gem source's root.
func (h *Handler) Handle(c fiber.Ctx, req Request) error {
	read := c.Method() == fiber.MethodGet || c.Method() == fiber.MethodHead
	switch {
	case req.Path == "api/v1/gems" && c.Method() == fiber.MethodPost:
		return h.push(c, req)
	case req.Path == "api/v1/gems/yank" && c.Method() == fiber.MethodDelete:
		return h.yank(c, req)
	case !read:
		return text(c, fiber.StatusMethodNotAllowed, "a gem source takes gem push and gem yank, nothing else is written")
	case req.Path == "names" || req.Path == "versions" || strings.HasPrefix(req.Path, "info/"):
		return h.index(c, req)
	case strings.HasPrefix(req.Path, "gems/"):
		return h.file(c, req, strings.TrimPrefix(req.Path, "gems/"))
	case strings.HasPrefix(req.Path, quickDir) && strings.HasSuffix(req.Path, ".gemspec.rz"):
		return h.quick(c, req, strings.TrimSuffix(strings.TrimPrefix(req.Path, quickDir), ".gemspec.rz"))
	}

	return text(c, fiber.StatusNotFound, "not found")
}

// index answers names, versions or info/<gem>, built from the gems held, with their digests so Bundler appends to
// its copy and checks it.
func (h *Handler) index(c fiber.Ctx, req Request) error {
	gems, err := h.Runtime.Store.Package.InFormat(c.Context(), req.Repo.ID, Format)
	if err != nil {
		return response.Internal(c, err)
	}

	idx := build(gems)
	var body []byte
	switch req.Path {
	case "names":
		body = idx.names()
	case "versions":
		body = idx.versions()
	default:
		name := strings.TrimPrefix(req.Path, "info/")
		info, ok := idx.info[name]
		if !ok {
			return text(c, fiber.StatusNotFound, "not found")
		}

		body = info
	}

	return serveIndex(c, req.Repo, body)
}

// serveIndex writes an index file with an ETag of its MD5 and a Repr-Digest of its SHA-256, a 304 to a client holding
// it and a 206 to a range, as rubygems.org answers.
func serveIndex(c fiber.Ctx, r *repomodel.Repo, body []byte) error {
	sum, digest := md5.Sum(body), sha256.Sum256(body) //nolint:gosec // see the import.
	etag := `"` + hex.EncodeToString(sum[:]) + `"`
	c.Set(fiber.HeaderETag, etag)
	c.Set("Repr-Digest", "sha-256=:"+base64.StdEncoding.EncodeToString(digest[:])+":")
	c.Set(fiber.HeaderContentType, "text/plain; charset=utf-8")
	c.Set(fiber.HeaderAcceptRanges, "bytes")
	c.Set(fiber.HeaderCacheControl, cacheControl(r, false))
	if strings.Contains(c.Get(fiber.HeaderIfNoneMatch), etag) {
		return c.SendStatus(fiber.StatusNotModified)
	}

	offset, length, ranged, ok := mirror.ParseRange(c.Get(fiber.HeaderRange), int64(len(body)))
	if !ok {
		c.Set(fiber.HeaderContentRange, fmt.Sprintf("bytes */%d", len(body)))

		return c.SendStatus(fiber.StatusRequestedRangeNotSatisfiable)
	}

	if ranged {
		c.Status(fiber.StatusPartialContent)
		c.Set(fiber.HeaderContentRange, fmt.Sprintf("bytes %d-%d/%d", offset, offset+length-1, len(body)))
		body = body[offset : offset+length]
	}

	if c.Method() == fiber.MethodHead {
		return c.SendStatus(c.Response().StatusCode())
	}

	return c.Send(body)
}

// file answers a gem.
func (h *Handler) file(c fiber.Ctx, req Request, file string) error {
	p, err := h.Runtime.Store.Package.AtPath(c.Context(), req.Repo.ID, Format, "gems/"+file)
	if err != nil {
		return response.Internal(c, err)
	}

	if p == nil {
		return text(c, fiber.StatusNotFound, "not found")
	}

	body, n, err := h.Runtime.Blob.Open(c.Context(), p.BlobHash)
	if err != nil {
		return response.Internal(c, err)
	}

	c.Set(fiber.HeaderContentType, fiber.MIMEOctetStream)
	c.Set(fiber.HeaderCacheControl, cacheControl(req.Repo, true))
	c.Set(fiber.HeaderETag, `"`+p.BlobHash+`"`)

	return c.SendStream(body, int(n))
}

// quickDir is where gem install asks for a version's specification.
const quickDir = "quick/Marshal.4.8/"

// quick answers a version's specification in Ruby's Marshal, deflated, written from the spec read at push.
func (h *Handler) quick(c fiber.Ctx, req Request, full string) error {
	gems, err := h.Runtime.Store.Package.InFormat(c.Context(), req.Repo.ID, Format)
	if err != nil {
		return response.Internal(c, err)
	}

	var s Spec
	for _, p := range gems {
		if p.Path == "gems/"+full+".gem" {
			raw, _ := json.Marshal(p.Fields[FieldSpec], jsontext.AllowInvalidUTF8(true))
			_ = json.Unmarshal(raw, &s, jsontext.AllowInvalidUTF8(true))

			break
		}
	}

	if s.Name == "" {
		return text(c, fiber.StatusNotFound, "not found")
	}

	body, err := quickSpec(&s)
	if err != nil {
		return response.Internal(c, err)
	}

	c.Set(fiber.HeaderContentType, fiber.MIMEOctetStream)
	c.Set(fiber.HeaderCacheControl, cacheControl(req.Repo, true))
	if c.Method() == fiber.MethodHead {
		return c.SendStatus(fiber.StatusOK)
	}

	return c.Send(body)
}

// push takes gem push: a gem file as the body, the API key in Authorization, a version once pushed never again.
func (h *Handler) push(c fiber.Ctx, req Request) error {
	rc, ok, err := req.Access(domain.NeedWrite)
	if err != nil {
		return response.Internal(c, err)
	}

	if !ok || rc == nil {
		return text(c, fiber.StatusUnauthorized, "an access token with the write permission is the API key, "+
			"GEM_HOST_API_KEY=<token> gem push --host <source>")
	}

	limit := h.Runtime.Config.Limits.UploadBytes()
	sp, err := pkg.Spool(body(c), limit)
	if errors.Is(err, pkg.ErrTooLarge) {
		return text(c, fiber.StatusRequestEntityTooLarge, "the gem is larger than limits.upload")
	}

	if err != nil {
		return response.Internal(c, err)
	}

	defer func() { _ = sp.Close() }()

	spec, err := Parse(sp.Reader())
	if err != nil {
		return text(c, fiber.StatusUnprocessableEntity, err.Error())
	}

	hash, size, err := h.Runtime.Blob.Put(c.Context(), sp.Reader())
	if err != nil {
		return response.Internal(c, err)
	}

	fields := map[string]any{}
	raw, _ := jsonnum.Marshal(spec)
	_ = jsonnum.Unmarshal(raw, &fields)
	p := &repomodel.Package{
		ID: ids.New(), RepoID: req.Repo.ID, Format: Format, Name: spec.Name, Version: spec.Version, Arch: spec.Platform,
		Path: "gems/" + spec.File(), BlobHash: hash, Size: size, MD5: sp.MD5, SHA1: sp.SHA1, SHA512: sp.SHA512,
		Summary: spec.Summary, Fields: map[string]any{FieldSpec: fields}, UploadedBy: rc.User.Email,
	}
	if err := h.Runtime.Store.Package.Create(c.Context(), p, rc.User.ID); err != nil {
		if database.UniqueViolation(err, "") {
			return text(c, fiber.StatusConflict, fmt.Sprintf("%s %s is pushed already, push it under a new version",
				spec.Name, spec.Full()))
		}

		return response.Internal(c, err)
	}

	metrics.PackagesUploaded.Add(Format)
	h.event("package.uploaded", req.Repo, p)

	return text(c, fiber.StatusOK, fmt.Sprintf("Successfully registered gem: %s (%s)", spec.Name, spec.Full()))
}

// yank takes gem yank: the version named by gem_name, version and platform is removed from the source.
func (h *Handler) yank(c fiber.Ctx, req Request) error {
	rc, ok, err := req.Access(domain.NeedDelete)
	if err != nil {
		return response.Internal(c, err)
	}

	if !ok || rc == nil {
		return text(c, fiber.StatusUnauthorized, "an access token with the delete permission is the API key")
	}

	name, version, platform := c.FormValue("gem_name"), c.FormValue("version"), c.FormValue("platform")
	platform = cmp.Or(platform, "ruby")

	full := version
	if platform != "ruby" {
		full += "-" + platform
	}

	p, err := h.Runtime.Store.Package.AtPath(c.Context(), req.Repo.ID, Format, "gems/"+name+"-"+full+".gem")
	if err != nil {
		return response.Internal(c, err)
	}

	if p == nil {
		return text(c, fiber.StatusNotFound, fmt.Sprintf("%s %s is not in the source", name, full))
	}

	if err := h.Runtime.Store.Package.Delete(c.Context(), p.ID); err != nil {
		return response.Internal(c, err)
	}

	h.event("package.deleted", req.Repo, p)

	return text(c, fiber.StatusOK, fmt.Sprintf("Successfully deleted gem: %s (%s)", name, full))
}

func (h *Handler) event(kind string, r *repomodel.Repo, p *repomodel.Package) {
	h.Runtime.Events.Publish(eventbus.Event{Type: kind, RepoID: r.ID, Repo: r.Name, ProjectID: r.ProjectID,
		Payload: map[string]any{"id": p.ID, "name": p.Name, "version": p.Version, "arch": p.Arch, "format": Format,
			"dist": "", "component": "", "path": p.Path, "sha256": p.BlobHash, "size": p.Size}})
}

// compact is a source's compact index: its names in order, each one's info file, and when the first gem came.
type compact struct {
	order   []string
	full    map[string][]string
	info    map[string][]byte
	created time.Time
}

// build writes the compact index of the gems held, oldest first.
func build(gems []*repomodel.Package) *compact {
	idx := &compact{full: map[string][]string{}, info: map[string][]byte{}}
	lines := map[string]*bytes.Buffer{}
	for _, p := range gems {
		var s Spec
		raw, _ := json.Marshal(p.Fields[FieldSpec], jsontext.AllowInvalidUTF8(true))
		if json.Unmarshal(raw, &s, jsontext.AllowInvalidUTF8(true)) != nil || s.Name == "" {
			continue
		}

		if idx.created.IsZero() {
			idx.created = p.CreatedAt
		}

		b, ok := lines[s.Name]
		if !ok {
			b = bytes.NewBufferString("---\n")
			lines[s.Name] = b
			idx.order = append(idx.order, s.Name)
		}

		idx.full[s.Name] = append(idx.full[s.Name], s.Full())
		b.WriteString(infoLine(&s, p.BlobHash))
	}

	for name, b := range lines {
		idx.info[name] = b.Bytes()
	}

	return idx
}

// infoLine is a version's line of info/<gem>: version, runtime dependencies, the gem's SHA-256 and the Ruby and
// RubyGems it wants.
func infoLine(s *Spec, sha256hex string) string {
	deps := make([]string, 0, len(s.Deps))
	for _, d := range s.Deps {
		deps = append(deps, d.Name+":"+strings.Join(d.Requirements, "&"))
	}

	reqs := []string{"checksum:" + sha256hex}
	if r := wanted(s.RequiredRuby); r != "" {
		reqs = append(reqs, "ruby:"+r)
	}

	if r := wanted(s.RequiredRubygems); r != "" {
		reqs = append(reqs, "rubygems:"+r)
	}

	return s.Full() + " " + strings.Join(deps, ",") + "|" + strings.Join(reqs, ",") + "\n"
}

// wanted is a requirement as the index writes it, empty for one any version meets.
func wanted(reqs []string) string {
	if len(reqs) == 0 || slices.Equal(reqs, []string{">= 0"}) {
		return ""
	}

	return strings.Join(reqs, "&")
}

func (idx *compact) names() []byte {
	names := slices.Clone(idx.order)
	slices.Sort(names)

	return []byte("---\n" + strings.Join(names, "\n") + "\n")
}

// versions lists each gem with its versions and its info file's MD5, oldest gem first, as rubygems.org appends.
func (idx *compact) versions() []byte {
	created := idx.created
	if created.IsZero() {
		created = time.Unix(0, 0)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "created_at: %s\n---\n", created.UTC().Format(time.RFC3339))
	for _, name := range idx.order {
		sum := md5.Sum(idx.info[name]) //nolint:gosec // see the import.
		fmt.Fprintf(&b, "%s %s %s\n", name, strings.Join(idx.full[name], ","), hex.EncodeToString(sum[:]))
	}

	return []byte(b.String())
}

// cacheControl lets shared caches keep a public source's gems a day, an index is asked for every time.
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

// text answers as rubygems.org does, plain text gem prints.
func text(c fiber.Ctx, status int, msg string) error {
	c.Set(fiber.HeaderContentType, "text/plain; charset=utf-8")

	return c.Status(status).SendString(msg)
}

// body is the request body, the stream a large one arrives as or the bytes of a small one.
func body(c fiber.Ctx) io.Reader {
	if c.Request().IsBodyStream() {
		return c.Request().BodyStream()
	}

	return bytes.NewReader(c.Body())
}
