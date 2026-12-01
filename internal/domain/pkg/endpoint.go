package pkg

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/eventbus"
	"github.com/yousysadmin/pkgyard/internal/core/ids"
	"github.com/yousysadmin/pkgyard/internal/core/metrics"
	"github.com/yousysadmin/pkgyard/internal/core/paging"
	"github.com/yousysadmin/pkgyard/internal/core/response"
	"github.com/yousysadmin/pkgyard/internal/database"
	"github.com/yousysadmin/pkgyard/internal/domain"
	"github.com/yousysadmin/pkgyard/internal/domain/repo"
	"github.com/yousysadmin/pkgyard/internal/domain/signingkey"
	"github.com/yousysadmin/pkgyard/internal/domain/store"
	repomodel "github.com/yousysadmin/pkgyard/internal/models/repo"
	"github.com/yousysadmin/pkgyard/internal/pkgformat"
	"github.com/yousysadmin/pkgyard/internal/pkgformat/formats"
)

// List pages the packages of the repository :repo names, narrowed by ?format=, ?dist=, ?component=, ?arch= and ?q=,
// a part of the name.
func (h *Handler) List(c fiber.Ctx) error {
	r, err := repo.Load(c, h.Runtime.Store, c.Params("repo"))
	if err != nil {
		return err
	}

	pg := paging.From(c)
	f := store.PackageFilter{RepoID: r.ID, Format: c.Query("format"), Dist: c.Query("dist"), Component: c.Query("component"), Arch: c.Query("arch"),
		Name: c.Query("q")}

	list, total, err := h.Runtime.Store.Package.List(c.Context(), f, pg.Limit, pg.Offset)
	if err != nil {
		return response.Internal(c, err)
	}

	return response.Success(c, ListResponse{Packages: list, Total: total})
}

// load resolves the package :id names in the repository :repo names. One of another repository answers as missing.
func (h *Handler) load(c fiber.Ctx) (*repomodel.Repo, *repomodel.Package, error) {
	r, err := repo.Load(c, h.Runtime.Store, c.Params("repo"))
	if err != nil {
		return nil, nil, err
	}

	p, err := domain.LoadWhere(c, "package not found", func(ctx context.Context) (*repomodel.Package, error) {
		if !ids.Valid(c.Params("id")) {
			return nil, nil
		}

		return h.Runtime.Store.Package.Get(ctx, c.Params("id"))
	}, func(p *repomodel.Package) bool { return p.RepoID == r.ID })
	if err != nil {
		return nil, nil, err
	}

	return r, p, nil
}

// Get answers one package with what its format read from it.
func (h *Handler) Get(c fiber.Ctx) error {
	_, p, err := h.load(c)
	if err != nil {
		return err
	}

	return response.Success(c, GetResponse{Package: p})
}

// File streams a package's file, for the console, which reaches a private repository through the API.
func (h *Handler) File(c fiber.Ctx) error {
	_, p, err := h.load(c)
	if err != nil {
		return err
	}

	rc, size, err := h.Runtime.Blob.Open(c.Context(), p.BlobHash)
	if err != nil {
		return response.Internal(c, err)
	}

	c.Set(fiber.HeaderContentType, fiber.MIMEOctetStream)
	c.Attachment(path.Base(p.Path))

	return c.SendStream(rc, int(size))
}

// Delete removes a package from its repository. Its file stays in the blob store until no package names it.
func (h *Handler) Delete(c fiber.Ctx) error {
	r, p, err := h.load(c)
	if err != nil {
		return err
	}

	if frozen, err := h.frozen(c.Context(), r.ID, p.Format, p.Dist); err != nil || frozen {
		if err != nil {
			return response.Internal(c, err)
		}

		return response.Conflict(c, p.Dist+" "+errFrozen.Error())
	}

	if err := h.Runtime.Store.Package.Delete(c.Context(), p.ID); err != nil {
		return response.Internal(c, err)
	}

	if err := h.republish(c, r, p.Format, p.Dist); err != nil {
		return err
	}

	h.publish(EventDeleted, r, p)

	return response.NoContent(c)
}

// Upload takes the request body as one package file and puts it in the repository :repo names, under its format,
// told from the file or named by ?format=, at the place ?dist= and ?component= say. A package already at that place,
// or another file at the same path, is a conflict: a published file never changes under a client.
func (h *Handler) Upload(c fiber.Ctx) error {
	r, err := repo.Load(c, h.Runtime.Store, c.Params("repo"))
	if err != nil {
		return err
	}

	switch r.Type {
	case repomodel.NPM:
		return response.BadRequest(c, "an npm repository takes packages from npm publish")
	case repomodel.Gem:
		return response.BadRequest(c, "a gem repository takes gems from gem push")
	case repomodel.PyPI:
		return response.BadRequest(c, "a pypi repository takes files from twine upload")
	case repomodel.OCI:
		return response.BadRequest(c, "an OCI repository takes images from docker push")
	}

	if ups, err := h.Runtime.Store.Mirror.Upstreams(c.Context(), r.ID); err != nil {
		return response.Internal(c, err)
	} else if len(ups) > 0 {
		return response.BadRequest(c, "the repository mirrors "+ups[0].URL+", packages are uploaded to a "+
			"repository of their own")
	}

	var named pkgformat.Format
	if name := c.Query("format"); name != "" {
		f, ok := formats.Get(name)
		if !ok {
			return response.BadRequest(c, "format must be one of "+strings.Join(formats.Names(), ", "))
		}

		named = f
	}

	limit := h.Runtime.Config.Limits.UploadBytes()
	if n := c.Request().Header.ContentLength(); n > 0 && int64(n) > limit {
		return response.Coded(c, fiber.StatusRequestEntityTooLarge, ErrTooLarge.Error())
	}

	sp, err := Spool(body(c), limit)
	if errors.Is(err, ErrTooLarge) {
		return response.Coded(c, fiber.StatusRequestEntityTooLarge, err.Error())
	}

	if err != nil {
		return response.Internal(c, err)
	}

	defer func(s *Spooled) { _ = s.Close() }(sp)

	if sp.Size == 0 {
		return response.BadRequest(c, "the request body is the package file, it is empty")
	}

	format, meta, err := parse(named, sp)
	if errors.Is(err, pkgformat.ErrNotPackage) {
		return response.BadRequest(c, err.Error())
	}

	if err != nil {
		return response.Internal(c, err)
	}

	target, err := targetOf(format, c.Query("dist"), c.Query("component"))
	if err != nil {
		return response.BadRequest(c, err.Error())
	}

	if frozen, err := h.frozen(c.Context(), r.ID, format.Name(), target.Dist); err != nil || frozen {
		if err != nil {
			return response.Internal(c, err)
		}

		return response.Conflict(c, target.Dist+" "+errFrozen.Error())
	}

	if repo.NeedsRSA(format) {
		if err := h.checkRSA(c, r, format); err != nil {
			return err
		}
	}

	// The same package sent again is the one held, told before it is signed: a signature made again is never the
	// same bytes, what it leaves as it is always is.
	content, err := contentDigest(format, sp)
	if err != nil {
		return response.Internal(c, err)
	}

	if same, err := h.holds(c, r, format, target, meta, content); err != nil || same != nil {
		if err != nil {
			return err
		}

		return response.ConflictCode(c, ConflictExists, fmt.Sprintf("%s %s %s is already in %s %s", same.Name,
			same.Version, same.Arch, same.Format, place(same)))
	}

	if signer, ok := format.(pkgformat.PackageSigner); ok && wantsSignature(r.SignPackages, meta) {
		signed, signedMeta, err := h.sign(c.Context(), r, format, signer, sp, limit)
		if err != nil {
			return response.Internal(c, fmt.Errorf("signing the package: %w", err))
		}

		defer func(s *Spooled) { _ = s.Close() }(signed)

		sp, meta = signed, signedMeta
	}

	if signer, ok := format.(pkgformat.DetachedSigner); ok && r.SignPackages != repomodel.SignOff {
		key, err := signingkey.Signer(c.Context(), h.Runtime, r.SigningKeyID)
		if err != nil {
			return response.Internal(c, err)
		}

		if err := signer.SignDetached(sp.Reader(), meta, key); err != nil {
			return response.Internal(c, fmt.Errorf("signing the package: %w", err))
		}
	}

	p := &repomodel.Package{
		ID: ids.New(), RepoID: r.ID, Format: format.Name(), Dist: target.Dist, Component: target.Component,
		Name: meta.Name, Version: meta.Version, Arch: meta.Arch, Path: format.Path(target, meta),
		BlobHash: sp.SHA256, ContentHash: content, Size: sp.Size, MD5: sp.MD5, SHA1: sp.SHA1, SHA512: sp.SHA512,
		Summary: meta.Summary, Fields: meta.Fields,
	}

	held, err := h.Runtime.Store.Package.AtPath(c.Context(), r.ID, p.Format, p.Path)
	if err != nil {
		return response.Internal(c, err)
	}

	if held != nil && held.BlobHash != p.BlobHash {
		return response.ConflictCode(c, ConflictPathTaken,
			fmt.Sprintf("%s already holds another file, upload it under a new version", p.Path))
	}

	hash, _, err := h.Runtime.Blob.Put(c.Context(), sp.Reader())
	if err != nil {
		return response.Internal(c, err)
	}

	if hash != p.BlobHash {
		return response.Internal(c, fmt.Errorf("blob store hashed the upload as %s, not %s", hash, p.BlobHash))
	}

	rc := domain.GetRequestContext(c)
	p.UploadedBy = rc.User.Email
	if err := h.Runtime.Store.Package.Create(c.Context(), p, rc.User.ID); err != nil {
		if database.UniqueViolation(err, "") {
			return response.ConflictCode(c, ConflictExists,
				fmt.Sprintf("%s %s %s is already in %s %s", p.Name, p.Version, p.Arch, p.Format, place(p)))
		}

		return response.Internal(c, err)
	}

	if err := h.republish(c, r, p.Format, p.Dist); err != nil {
		return err
	}

	metrics.PackagesUploaded.Add(p.Format)
	h.publish(EventUploaded, r, p)

	return response.Created(c, GetResponse{Package: p})
}

// contentDigest is what tells the upload from another package however it is signed, its sha256 for a format that is
// not signed into the file.
func contentDigest(format pkgformat.Format, sp *Spooled) (string, error) {
	signer, ok := format.(pkgformat.PackageSigner)
	if !ok {
		return sp.SHA256, nil
	}

	return signer.ContentDigest(sp.Reader())
}

// holds is the package held at the upload's place of the same content, nil for none. A row stored before content
// hashes were kept has its own worked out of its file, and kept.
func (h *Handler) holds(c fiber.Ctx, r *repomodel.Repo, format pkgformat.Format, target pkgformat.Target,
	meta *pkgformat.Meta, content string,
) (*repomodel.Package, error) {
	ctx := c.Context()
	held, err := h.Runtime.Store.Package.AtPath(ctx, r.ID, format.Name(), format.Path(target, meta))
	if err != nil {
		return nil, response.Internal(c, err)
	}

	if held == nil || held.Dist != target.Dist || held.Component != target.Component || held.Name != meta.Name ||
		held.Version != meta.Version || held.Arch != meta.Arch {
		return nil, nil
	}

	signer, signs := format.(pkgformat.PackageSigner)
	if held.ContentHash == "" && signs {
		rc, _, err := h.Runtime.Blob.Open(ctx, held.BlobHash)
		if err != nil {
			return nil, response.Internal(c, err)
		}

		defer func() { _ = rc.Close() }()

		if held.ContentHash, err = signer.ContentDigest(rc); err != nil {
			return nil, response.Internal(c, fmt.Errorf("the content of %s: %w", held.Path, err))
		}

		if err := h.Runtime.Store.Package.SetContentHash(ctx, held.ID, held.ContentHash); err != nil {
			return nil, response.Internal(c, err)
		}
	}

	if held.ContentHash != content && held.BlobHash != content {
		return nil, nil
	}

	return held, nil
}

// wantsSignature reports whether the repository's policy signs this upload.
func wantsSignature(policy repomodel.SignPackages, meta *pkgformat.Meta) bool {
	switch policy {
	case repomodel.SignAll:
		return true
	case repomodel.SignUnsigned:
		signed, _ := meta.Fields[pkgformat.FieldSigned].(bool)

		return !signed
	default:
		return false
	}
}

// sign writes the upload signed with the repository's key to a new spool and reads it again, its header having
// moved. The caller closes the spool.
func (h *Handler) sign(ctx context.Context, r *repomodel.Repo, format pkgformat.Format, signer pkgformat.PackageSigner,
	sp *Spooled, limit int64,
) (*Spooled, *pkgformat.Meta, error) {
	key, err := signingkey.Signer(ctx, h.Runtime, r.SigningKeyID)
	if err != nil {
		return nil, nil, err
	}

	pr, pw := io.Pipe()
	go func() { pw.CloseWithError(signer.SignPackage(sp.Reader(), pw, key)) }()

	// A signature adds a few hundred bytes, the limit has room for them.
	signed, err := Spool(pr, limit+1<<20)
	_ = pr.Close()
	if err != nil {
		return nil, nil, err
	}

	meta, err := format.Parse(signed.Reader())
	if err != nil {
		_ = signed.Close()

		return nil, nil, err
	}

	return signed, meta, nil
}

// parse reads the upload as the format named, or as the one it is of when none is.
func parse(named pkgformat.Format, sp *Spooled) (pkgformat.Format, *pkgformat.Meta, error) {
	if named == nil {
		return formats.Detect(sp.Reader)
	}

	meta, err := named.Parse(sp.Reader())

	return named, meta, err
}

// targetOf is where a package of format goes for the dist and component asked. A format that takes no dist, pacman,
// passes over one, so a push of several formats names the dist once.
func targetOf(format pkgformat.Format, dist, component string) (pkgformat.Target, error) {
	t, err := format.Target(dist, component)
	if err != nil && dist != "" {
		if t2, err2 := format.Target("", component); err2 == nil {
			return t2, nil
		}
	}

	return t, err
}

// checkRSA refuses an upload of a format that signs its index with the key's RSA half when the key has none.
func (h *Handler) checkRSA(c fiber.Ctx, r *repomodel.Repo, format pkgformat.Format) error {
	k, err := h.Runtime.Store.SigningKey.Get(c.Context(), r.SigningKeyID)
	if err != nil || k == nil {
		return response.Internal(c, fmt.Errorf("repository %s has no key: %w", r.ID, err))
	}

	if !repo.IsRSA(k) {
		return response.BadRequest(c, fmt.Sprintf("%s signs its index with an RSA key, the repository's key %s is %s, "+
			"give the repository an RSA key first", format.Name(), k.Name, k.Algorithm))
	}

	return nil
}

// republish asks for the index of the format's dist to be built again and wakes the publisher.
func (h *Handler) republish(c fiber.Ctx, r *repomodel.Repo, format, dist string) error {
	if err := h.Runtime.Store.Publish.Request(c.Context(), r.ID, format, dist, time.Now().UTC()); err != nil {
		return response.Internal(c, err)
	}

	h.Runtime.WakePublisher()

	return nil
}

// body is the request body as a reader: the stream a large upload arrives as, or the bytes of a small one.
func body(c fiber.Ctx) io.Reader {
	if c.Request().IsBodyStream() {
		return c.Request().BodyStream()
	}

	return bytes.NewReader(c.Body())
}

// place names where a package is, its dist and component as far as the format has them.
func place(p *repomodel.Package) string {
	switch {
	case p.Dist != "" && p.Component != "":
		return p.Dist + "/" + p.Component
	case p.Dist != "":
		return p.Dist
	default:
		return "the repository"
	}
}

func (h *Handler) publish(kind string, r *repomodel.Repo, p *repomodel.Package) {
	h.Runtime.Events.Publish(eventbus.Event{Type: kind, RepoID: r.ID, Repo: r.Name, ProjectID: r.ProjectID,
		Payload: map[string]any{"id": p.ID, "name": p.Name, "version": p.Version, "arch": p.Arch, "format": p.Format,
			"dist": p.Dist, "component": p.Component, "path": p.Path, "sha256": p.BlobHash, "size": p.Size}})
}
