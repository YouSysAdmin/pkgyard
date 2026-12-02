// Package serve answers package managers: the files of a repository at /r/<project>/<repo>/<path>, as the
// repository's format lays them out. A public repository is anyone's to read, a private one needs a token of its
// project that reads repositories.
package serve

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/blob"
	"github.com/yousysadmin/pkgyard/internal/core/env"
	"github.com/yousysadmin/pkgyard/internal/core/pgp"
	"github.com/yousysadmin/pkgyard/internal/core/response"
	"github.com/yousysadmin/pkgyard/internal/core/window"
	"github.com/yousysadmin/pkgyard/internal/domain"
	"github.com/yousysadmin/pkgyard/internal/domain/gem"
	"github.com/yousysadmin/pkgyard/internal/domain/mirror"
	"github.com/yousysadmin/pkgyard/internal/domain/npm"
	"github.com/yousysadmin/pkgyard/internal/domain/oci"
	"github.com/yousysadmin/pkgyard/internal/domain/project"
	"github.com/yousysadmin/pkgyard/internal/domain/pypi"
	"github.com/yousysadmin/pkgyard/internal/domain/repo"
	"github.com/yousysadmin/pkgyard/internal/domain/signingkey"
	tokenmodel "github.com/yousysadmin/pkgyard/internal/models/accesstoken"
	"github.com/yousysadmin/pkgyard/internal/models/permission"
	projectmodel "github.com/yousysadmin/pkgyard/internal/models/project"
	repomodel "github.com/yousysadmin/pkgyard/internal/models/repo"
	"github.com/yousysadmin/pkgyard/internal/pkgformat"
	"github.com/yousysadmin/pkgyard/internal/pkgformat/formats"
)

// Realm is what a refusal asks credentials for, so apt and its kin know to send them.
const Realm = `Basic realm="pkgyard"`

// Handler serves the repositories.
type Handler struct {
	Runtime *env.Runtime

	// Caller resolves the credential a request carries. A refusal is why it is not accepted, "authentication
	// required" when there is none, err a failure to find out.
	Caller func(c fiber.Ctx) (rc *domain.RequestContext, refusal string, err error)

	// Failures counts refused credentials per address, nil for no limit.
	Failures *window.Counter

	// Mirror serves a format the repository mirrors from an upstream, nil for none.
	Mirror *mirror.Mirror

	// NPM serves the npm registry under a repository's npm directory, nil for none.
	NPM *npm.Handler

	// Gem serves a private gem source, a gem repository without an upstream, nil for none.
	Gem *gem.Handler

	// PyPI serves a Python package index at a pypi repository's root, nil for none.
	PyPI *pypi.Handler

	// OCI serves the registry API of the OCI repositories under /v2/, nil for none.
	OCI *oci.Handler
}

// Serve answers GET and HEAD of one file of a repository, or of a directory, listed when the repository is browsed.
func (h *Handler) Serve(c fiber.Ctx) error {
	// The router drops a trailing slash from the parameter, the request's path keeps it.
	raw := c.Params("*")
	dir := raw == "" || strings.HasSuffix(c.Path(), "/")
	p, ok := cleanPath(raw)
	if !ok && raw != "" {
		return response.NotFound(c, "not found")
	}

	r, err := h.Runtime.Store.Repo.ByPath(c.Context(), c.Params("project"), c.Params("repo"))
	if err != nil {
		return response.Internal(c, err)
	}

	// An unknown repository and a private one the caller may not read answer alike to a caller without
	// credentials: the refusal asks for them either way, so a name is not confirmed.
	if r == nil {
		return h.refuse(c)
	}

	// Past the refused credentials an address may send, nothing that takes one is answered, whatever the type.
	writing := c.Method() != fiber.MethodGet && c.Method() != fiber.MethodHead
	if (writing || r.Visibility != repomodel.Public) && h.overLimit(c) {
		return response.Coded(c, fiber.StatusTooManyRequests, "too many refused tokens from this address, try again in a minute")
	}

	// An npm repository is a registry at its root, written to as well, publish and dist-tags, each checked by the
	// npm handler.
	if r.Type == repomodel.NPM && h.NPM != nil {
		if !writing && r.Visibility != repomodel.Public {
			allowed, err := h.reads(c, r)
			if err != nil {
				return response.Internal(c, err)
			}

			if !allowed {
				return h.refuse(c)
			}
		}

		return h.NPM.Handle(c, npm.Request{Repo: r, Path: p, Base: repo.URL(c, h.Runtime.Config, r),
			Access: func(need domain.Need) (*domain.RequestContext, bool, error) { return h.access(c, r, need) }})
	}

	// A pypi repository is an index at its root, written to by twine upload, which the pypi handler checks.
	if r.Type == repomodel.PyPI && h.PyPI != nil {
		if !writing && r.Visibility != repomodel.Public {
			allowed, err := h.reads(c, r)
			if err != nil {
				return response.Internal(c, err)
			}

			if !allowed {
				return h.refuse(c)
			}
		}

		return h.PyPI.Handle(c, pypi.Request{Repo: r, Path: p, Base: repo.URL(c, h.Runtime.Config, r),
			Access: func(need domain.Need) (*domain.RequestContext, bool, error) { return h.access(c, r, need) }})
	}

	// A gem repository is a source at its root: a mirror of its upstream, or a private one gem push writes to.
	if r.Type == repomodel.Gem {
		return h.gemSource(c, r, p, writing)
	}

	if writing {
		return response.Coded(c, fiber.StatusMethodNotAllowed, "a repository is read here, packages are uploaded through the API")
	}

	if r.Visibility != repomodel.Public {
		allowed, err := h.reads(c, r)
		if err != nil {
			return response.Internal(c, err)
		}

		if !allowed {
			return h.refuse(c)
		}
	}

	// A system repository mirroring an OS repository serves its one format from the upstream, nothing else of it.
	ups, err := h.Runtime.Store.Mirror.Upstreams(c.Context(), r.ID)
	if err != nil {
		return response.Internal(c, err)
	}

	if len(ups) > 0 {
		up := ups[0]
		// A mirror that signs the upstream's indexes again serves the key machines trust, its own.
		if up.Resign && !dir && isKey(p) && r.SigningKeyID != "" {
			return h.key(c, r, p)
		}

		name, rest, _ := strings.Cut(p, "/")
		if dir || name != up.Format || rest == "" || h.Mirror == nil {
			return response.NotFound(c, "not found")
		}

		if mirror.Resigned(up, rest, r.Name) {
			signer, err := signingkey.Signer(c.Context(), h.Runtime, r.SigningKeyID)
			if err != nil {
				return response.Internal(c, err)
			}

			return h.Mirror.Resign(c, up, rest, r.Visibility == repomodel.Public, signer, r.Name)
		}

		return h.Mirror.Serve(c, up, rest, r.Visibility == repomodel.Public)
	}

	if dir {
		if !r.Browse {
			return response.NotFound(c, "not found")
		}

		// The root asked without its slash, so the listing's relative links resolve under the repository.
		if !strings.HasSuffix(c.Path(), "/") {
			return c.Redirect().Status(fiber.StatusMovedPermanently).To(c.Path() + "/")
		}

		return h.browse(c, r, p)
	}

	return h.file(c, r, p)
}

// mirrored answers a path of a repository that mirrors its upstream, a 404 without one.
// gemSource answers a gem repository: through the mirror when it has an upstream, read alone, or as the private source
// its gems are pushed to, the gem handler checking a push or a yank.
func (h *Handler) gemSource(c fiber.Ctx, r *repomodel.Repo, p string, writing bool) error {
	up, err := h.Runtime.Store.Mirror.Upstream(c.Context(), r.ID, string(r.Type))
	if err != nil {
		return response.Internal(c, err)
	}

	if up != nil && writing {
		return response.Coded(c, fiber.StatusMethodNotAllowed, "the repository mirrors its upstream, "+
			"private gems are pushed to a gem repository without one")
	}

	if !writing && r.Visibility != repomodel.Public {
		allowed, err := h.reads(c, r)
		if err != nil {
			return response.Internal(c, err)
		}

		if !allowed {
			return h.refuse(c)
		}
	}

	if up != nil {
		if p == "" || h.Mirror == nil {
			return response.NotFound(c, "not found")
		}

		return h.Mirror.Serve(c, up, p, r.Visibility == repomodel.Public)
	}

	if h.Gem == nil {
		return response.NotFound(c, "not found")
	}

	return h.Gem.Handle(c, gem.Request{Repo: r, Path: p,
		Access: func(need domain.Need) (*domain.RequestContext, bool, error) { return h.access(c, r, need) }})
}

// The names the repository's public key is served at, beside its files: OpenPGP armored and binary, and the RSA
// half apk keeps, also under the name its index's signature names, pgp.RSAKeyName.
const (
	KeyArmored = "key.asc"
	KeyBinary  = "key.gpg"
	KeyRSA     = "key.rsa.pub"
)

// file streams a key from the repository's root, or from a format's directory, the first segment of full, the
// package stored at that path or at the path the format serves it from as well, or the index file published there.
func (h *Handler) file(c fiber.Ctx, r *repomodel.Repo, full string) error {
	if isKey(full) {
		return h.key(c, r, full)
	}

	name, p, _ := strings.Cut(full, "/")
	format, ok := formats.Get(name)
	if !ok || p == "" {
		return h.notFound(c, r, full)
	}

	if sig, ok := strings.CutSuffix(p, ".sig"); ok {
		if done, err := h.detachedSig(c, r, format, sig); done || err != nil {
			return err
		}
	}

	pkg, err := h.Runtime.Store.Package.AtPath(c.Context(), r.ID, name, p)
	if err == nil && pkg == nil {
		if alias := format.Alias(p); alias != "" {
			pkg, err = h.Runtime.Store.Package.AtPath(c.Context(), r.ID, name, alias)
		}
	}

	if err != nil {
		return response.Internal(c, err)
	}

	if pkg != nil {
		if url := h.presigned(c, pkg.BlobHash); url != "" {
			return c.Redirect().Status(fiber.StatusFound).To(url)
		}

		// A package at a path never changes, a client may keep it.
		return h.blob(c, pkg.BlobHash, pkg.Size, pkg.CreatedAt, cacheControl(r, true))
	}

	idx, err := h.Runtime.Store.Publish.File(c.Context(), r.ID, name, p)
	if err != nil {
		return response.Internal(c, err)
	}

	if idx != nil {
		// An index changes with every publish, a client asks again each time, a 304 when it has not.
		return h.blob(c, idx.BlobHash, idx.Size, idx.PublishedAt, cacheControl(r, false))
	}

	return h.notFound(c, r, full)
}

// notFound answers a path that names no file: a redirect to the listing when the repository is browsed and the path
// is a directory asked without its slash, a 404 otherwise.
func (h *Handler) notFound(c fiber.Ctx, r *repomodel.Repo, full string) error {
	if r.Browse {
		isDir, err := h.isDir(c, r, full)
		if err != nil {
			return response.Internal(c, err)
		}

		if isDir {
			return c.Redirect().Status(fiber.StatusMovedPermanently).To(c.Path() + "/")
		}
	}

	return response.NotFound(c, "not found")
}

// isKey reports whether a path names the repository's public key, which is served at the root.
func isKey(p string) bool {
	return p == KeyArmored || p == KeyBinary || p == KeyRSA || (strings.HasSuffix(p, ".rsa.pub") && !strings.Contains(p, "/"))
}

// presigned is where a client reads a package straight from the bucket, empty to stream it through the server: the
// store presigns none, storage.s3.redirect is off, or signing failed, which streaming still serves. Indexes are
// small and change, they always come through the server.
func (h *Handler) presigned(c fiber.Ctx, hash string) string {
	s3 := h.Runtime.Config.Storage.S3
	signer, ok := h.Runtime.Blob.(blob.Presigner)
	if !ok || !s3.Redirect {
		return ""
	}

	url, err := signer.PresignGet(c.Context(), hash, s3.RedirectTTL)
	if err != nil {
		h.Runtime.Log.Warn("presigning a package, streamed instead", "err", err)

		return ""
	}

	return url
}

// blob streams a stored file with its hash as its ETag, a 304 to a client that holds it.
func (h *Handler) blob(c fiber.Ctx, hash string, size int64, modified time.Time, cache string) error {
	etag := `"` + hash + `"`
	c.Set(fiber.HeaderETag, etag)
	c.Set(fiber.HeaderLastModified, modified.UTC().Format(http.TimeFormat))
	c.Set(fiber.HeaderCacheControl, cache)
	c.Set(fiber.HeaderContentType, fiber.MIMEOctetStream)
	if match := c.Get(fiber.HeaderIfNoneMatch); match != "" && strings.Contains(match, etag) {
		return c.SendStatus(fiber.StatusNotModified)
	}

	if c.Method() == fiber.MethodHead {
		c.Set(fiber.HeaderContentLength, fmt.Sprint(size))

		return c.SendStatus(fiber.StatusOK)
	}

	body, n, err := h.Runtime.Blob.Open(c.Context(), hash)
	if err != nil {
		return response.Internal(c, err)
	}

	return c.SendStream(body, int(n))
}

// detachedSig answers the signature kept beside a package's file, done false when p names no signed package.
func (h *Handler) detachedSig(c fiber.Ctx, r *repomodel.Repo, format pkgformat.Format, p string) (bool, error) {
	ref, err := h.Runtime.Store.Package.AtPath(c.Context(), r.ID, format.Name(), p)
	if err == nil && ref == nil {
		if alias := format.Alias(p); alias != "" {
			ref, err = h.Runtime.Store.Package.AtPath(c.Context(), r.ID, format.Name(), alias)
		}
	}

	if err != nil || ref == nil {
		return err != nil, err
	}

	pkg, err := h.Runtime.Store.Package.Get(c.Context(), ref.ID)
	if err != nil || pkg == nil {
		return true, response.Internal(c, err)
	}

	encoded, _ := pkg.Fields[pkgformat.FieldDetachedSig].(string)
	sig, err := base64.StdEncoding.DecodeString(encoded)
	if encoded == "" || err != nil {
		return false, nil
	}

	c.Set(fiber.HeaderCacheControl, cacheControl(r, true))
	c.Set(fiber.HeaderContentType, "application/pgp-signature")

	return true, c.Send(sig)
}

// key answers the repository's public key, armored as key.asc, binary as key.gpg, what a client trusts.
func (h *Handler) key(c fiber.Ctx, r *repomodel.Repo, name string) error {
	k, err := h.Runtime.Store.SigningKey.Get(c.Context(), r.SigningKeyID)
	if err != nil || k == nil {
		return response.Internal(c, fmt.Errorf("repository %s has no key: %w", r.ID, err))
	}

	c.Set(fiber.HeaderCacheControl, cacheControl(r, false))
	if name == KeyRSA || strings.HasSuffix(name, ".rsa.pub") {
		if name != KeyRSA && name != pgp.RSAKeyName(k.Fingerprint) {
			return response.NotFound(c, "not found")
		}

		key, err := pgp.ParsePublic(k.PublicKey)
		if err != nil {
			return response.Internal(c, err)
		}

		data, err := key.RSAPublicPEM()
		if err != nil {
			return response.NotFound(c, "the repository's key is not RSA")
		}

		c.Set(fiber.HeaderContentType, "application/x-pem-file")

		return c.Send(data)
	}

	if name == KeyArmored {
		c.Set(fiber.HeaderContentType, "application/pgp-keys")

		return c.SendString(k.PublicKey)
	}

	data, err := pgp.Dearmor(k.PublicKey)
	if err != nil {
		return response.Internal(c, err)
	}

	c.Set(fiber.HeaderContentType, fiber.MIMEOctetStream)

	return c.Send(data)
}

// reads reports whether the request's credential reads the repository: an account or a service account with
// repos:read in its project.
func (h *Handler) reads(c fiber.Ctx, r *repomodel.Repo) (bool, error) {
	_, ok, err := h.access(c, r, domain.NeedRead)

	return ok, err
}

// access resolves the request's credential and reports whether it reads the repository, or with write uploads to
// it: a token of its project, or of it, with write for that, an account or a service account with repos:read, and
// packages:write for that, in its project. The caller is answered for a write to be told who made it.
func (h *Handler) access(c fiber.Ctx, r *repomodel.Repo, need domain.Need) (*domain.RequestContext, bool, error) {
	rc, refusal, err := h.Caller(c)
	if err != nil {
		return nil, false, err
	}

	if refusal != "" {
		h.refused(c, refusal)

		return nil, false, nil
	}

	ctx, cancel := context.WithTimeout(c.Context(), 10*time.Second)
	defer cancel()

	// The audit of a write names who made it, in the repository's project.
	domain.SetRequestContext(c, rc)
	if rc.Project == nil {
		rc.Project = &projectmodel.Project{ID: r.ProjectID, Name: r.Project}
	}

	if rc.IsService() && rc.Service.ProjectID != r.ProjectID {
		return nil, false, nil
	}

	// An access token reads its project's repositories, or the one it is limited to, with write uploads and with
	// delete deletes too.
	if rc.IsToken() {
		ok := rc.Token.ProjectID == r.ProjectID && (rc.Token.RepoID == "" || rc.Token.RepoID == r.ID) &&
			tokenAllows(rc.Token.Permission, need)

		return rc, ok, nil
	}

	ok, err := project.ContextFor(ctx, h.Runtime.Store, rc, r.ProjectID)
	if err != nil || !ok {
		return nil, false, err
	}

	switch need {
	case domain.NeedDelete:
		return rc, rc.Permissions.Has(permission.ResourcePackages, permission.ActionDelete), nil
	case domain.NeedWrite:
		return rc, rc.Permissions.Has(permission.ResourcePackages, permission.ActionWrite), nil
	}

	return rc, rc.Permissions.Has(permission.ResourceRepos, permission.ActionRead), nil
}

func (h *Handler) refuse(c fiber.Ctx) error {
	c.Set(fiber.HeaderWWWAuthenticate, Realm)

	return response.Unauthorized(c, "this repository needs a token")
}

// overLimit reports whether the request's address has sent more refused credentials this minute than it may.
func (h *Handler) overLimit(c fiber.Ctx) bool {
	return h.Failures != nil && h.Failures.Over(c.IP(), h.Runtime.Config.RateLimit.TokenFailuresPerMinute)
}

// refused counts a credential that was sent and refused against the request's address. No credential is no failure.
func (h *Handler) refused(c fiber.Ctx, refusal string) {
	if refusal != "" && refusal != domain.NoCredential && h.Failures != nil {
		h.Failures.Add(c.IP())
	}
}

// cacheControl lets a shared cache keep a public repository's files and no shared cache a private one's. A package
// never changes at its path and is kept a day, an index or a key is asked for again every time.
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

// cleanPath is the path inside a repository, refused when it is empty or names a parent, a dot or an empty segment.
func cleanPath(p string) (string, bool) {
	if p == "" || strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/") {
		return "", false
	}

	for seg := range strings.SplitSeq(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", false
		}
	}

	return p, true
}

// tokenAllows reports whether a token's permission covers what a request needs.
func tokenAllows(p tokenmodel.Permission, need domain.Need) bool {
	switch need {
	case domain.NeedDelete:
		return p == tokenmodel.Delete
	case domain.NeedWrite:
		return p == tokenmodel.Write || p == tokenmodel.Delete
	}

	return true
}
