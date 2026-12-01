package npm

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/eventbus"
	"github.com/yousysadmin/pkgyard/internal/core/ids"
	"github.com/yousysadmin/pkgyard/internal/core/limitio"
	"github.com/yousysadmin/pkgyard/internal/core/metrics"
	"github.com/yousysadmin/pkgyard/internal/core/response"
	"github.com/yousysadmin/pkgyard/internal/database"
	"github.com/yousysadmin/pkgyard/internal/domain"
	"github.com/yousysadmin/pkgyard/internal/domain/mirror"
	"github.com/yousysadmin/pkgyard/internal/domain/pkg"
	repomodel "github.com/yousysadmin/pkgyard/internal/models/repo"
)

// version is a version npm takes: semver, a prerelease and build after it.
var version = regexp.MustCompile(`^v?\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?$`)

// tag is a dist-tag name, never one that reads as a version.
var tag = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9._-]{0,63}$`)

// metaLimit bounds a publish body without its tarball: the name, one version's manifest, its readme included.
const metaLimit = 16 << 20

// publishBody is what npm publish sends: the package with one version's manifest, the dist-tags to set and the
// tarball, base64.
type publishBody struct {
	Name        string                    `json:"name"`
	Versions    map[string]map[string]any `json:"versions"`
	DistTags    map[string]string         `json:"dist-tags"`
	Attachments map[string]struct {
		Data   string `json:"data"`
		Length int64  `json:"length"`
	} `json:"_attachments"`
}

// publish takes npm publish: one new version of a package, its tarball checked against the digests npm sent, the
// dist-tags it names set, latest when it names none.
func (h *Handler) publish(c fiber.Ctx, req Request, name string) error {
	rc, ok, err := req.Access(domain.NeedWrite)
	if err != nil {
		return response.Internal(c, err)
	}

	if !ok || rc == nil {
		return unauthorized(c)
	}

	// The tarball comes base64, a third larger than it is. It streams to disk as it arrives, only the rest of the
	// body, the manifest, is held.
	upload := h.Runtime.Config.Limits.UploadBytes()
	split := newSplitSource(body(c), upload/3*4+metaLimit, metaLimit)
	sp, err := pkg.Spool(base64.NewDecoder(base64.StdEncoding, split), upload)
	switch {
	case errors.Is(err, pkg.ErrTooLarge), errors.Is(err, errBodyTooLarge):
		return response.Coded(c, fiber.StatusRequestEntityTooLarge, "the package is larger than limits.upload")
	case errors.Is(err, errMetaTooLarge):
		return response.Coded(c, fiber.StatusRequestEntityTooLarge, errMetaTooLarge.Error())
	case errors.Is(err, errTwoAttachments), errors.Is(err, errBadData), errors.Is(err, errTooDeep),
		errors.Is(err, io.ErrUnexpectedEOF):
		return badRequest(c, "the body is not what npm publish sends: "+err.Error())
	case err != nil:
		if _, ok := errors.AsType[base64.CorruptInputError](err); ok {
			return badRequest(c, "the tarball is not base64")
		}

		return response.Internal(c, err)
	}

	defer func() { _ = sp.Close() }()

	var in publishBody
	if err := response.Unmarshal(split.Meta.Bytes(), &in); err != nil {
		return badRequest(c, "the body is not what npm publish sends: "+err.Error())
	}

	if in.Name != name || len(in.Versions) != 1 || len(in.Attachments) != 1 || split.attachment != 1 {
		return badRequest(c, "npm publish sends the package's name, one version and its tarball")
	}

	var ver string
	var manifest map[string]any
	for v, m := range in.Versions {
		ver, manifest = v, m
	}

	if !version.MatchString(ver) {
		return badRequest(c, fmt.Sprintf("%q is not a version npm takes", ver))
	}

	// A dist-tag is refused before anything is stored, never dropped after the version is.
	for t, v := range in.DistTags {
		if !tag.MatchString(t) {
			return badRequest(c, fmt.Sprintf("%q is not a dist-tag: a letter, then letters, digits, . _ or -", t))
		}

		if v != ver {
			return badRequest(c, fmt.Sprintf("the dist-tag %s names %s, not the version published, %s", t, v, ver))
		}
	}

	for _, a := range in.Attachments {
		if a.Length > 0 && sp.Size != a.Length {
			return badRequest(c, "the tarball does not decode to the length npm sent")
		}
	}

	sha512sum, err := hex.DecodeString(sp.SHA512)
	if err != nil {
		return response.Internal(c, err)
	}

	if d, ok := manifest["dist"].(map[string]any); ok {
		integrity, _ := d["integrity"].(string)
		if integrity != "" && integrity != "sha512-"+base64.StdEncoding.EncodeToString(sha512sum) {
			return badRequest(c, "the tarball is not the one its integrity names")
		}
	}

	hash, size, err := h.Runtime.Blob.Put(c.Context(), sp.Reader())
	if err != nil {
		return response.Internal(c, err)
	}

	delete(manifest, "_id")
	summary, _ := manifest["description"].(string)
	base := path.Base(name)
	p := &repomodel.Package{
		ID: ids.New(), RepoID: req.Repo.ID, Format: Format, Name: name, Version: ver,
		Path: name + "/-/" + base + "-" + ver + ".tgz", BlobHash: hash, Size: size,
		MD5: sp.MD5, SHA1: sp.SHA1, SHA512: sp.SHA512,
		Summary: summary, Fields: map[string]any{FieldManifest: manifest}, UploadedBy: rc.User.Email,
	}
	if sp.SHA256 != hash {
		return response.Internal(c, fmt.Errorf("blob store hashed the tarball as %s", hash))
	}

	if err := h.Runtime.Store.Package.Create(c.Context(), p, rc.User.ID); err != nil {
		if database.UniqueViolation(err, "") {
			return c.Status(fiber.StatusConflict).JSON(fiber.Map{"error": fmt.Sprintf(
				"%s %s is published already, publish it under a new version", name, ver)})
		}

		return response.Internal(c, err)
	}

	tags := in.DistTags
	if len(tags) == 0 {
		tags = map[string]string{"latest": ver}
	}

	for t, v := range tags {
		if err := h.Runtime.Store.NPM.SetTag(c.Context(), req.Repo.ID, name, t, v); err != nil {
			return response.Internal(c, err)
		}
	}

	metrics.PackagesUploaded.Add(Format)
	h.Runtime.Events.Publish(eventbus.Event{Type: "package.uploaded", RepoID: req.Repo.ID, Repo: req.Repo.Name,
		ProjectID: req.Repo.ProjectID, Payload: map[string]any{"id": p.ID, "name": p.Name, "version": p.Version,
			"arch": "", "format": Format, "dist": "", "component": "", "path": p.Path, "sha256": p.BlobHash,
			"size": p.Size}})

	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"ok": true, "id": name, "rev": p.ID})
}

// distTags answers npm dist-tag: the package's tags, a tag set to a version held, a tag removed.
func (h *Handler) distTags(c fiber.Ctx, req Request, p string) error {
	name, rest := splitName(p)
	if !mirror.NPMName.MatchString(name) || (rest != "dist-tags" && !strings.HasPrefix(rest, "dist-tags/")) {
		return notFound(c)
	}

	t := strings.TrimPrefix(strings.TrimPrefix(rest, "dist-tags"), "/")
	if c.Method() == fiber.MethodGet {
		tags, err := h.Runtime.Store.NPM.Tags(c.Context(), req.Repo.ID, name)
		if err != nil {
			return response.Internal(c, err)
		}

		return c.JSON(tags)
	}

	if !tag.MatchString(t) {
		return badRequest(c, "a dist-tag is a word, not a version")
	}

	// A tag is set with write, removed with delete, as a version is.
	need := domain.NeedWrite
	if c.Method() == fiber.MethodDelete {
		need = domain.NeedDelete
	}

	_, ok, err := req.Access(need)
	if err != nil {
		return response.Internal(c, err)
	}

	if !ok {
		return unauthorized(c)
	}

	switch c.Method() {
	case fiber.MethodPut:
		var v string
		raw, err := limitio.ReadAll(body(c), 4096)
		if err != nil {
			return badRequest(c, "the body is the version, a JSON string")
		}

		if err := response.Unmarshal(raw, &v); err != nil {
			return badRequest(c, "the body is the version, a JSON string")
		}

		p, err := h.Runtime.Store.Package.AtPath(c.Context(), req.Repo.ID, Format,
			name+"/-/"+path.Base(name)+"-"+v+".tgz")
		if err != nil {
			return response.Internal(c, err)
		}

		if p == nil {
			return badRequest(c, fmt.Sprintf("%s %s is not published here", name, v))
		}

		if err := h.Runtime.Store.NPM.SetTag(c.Context(), req.Repo.ID, name, t, v); err != nil {
			return response.Internal(c, err)
		}

		return c.Status(fiber.StatusCreated).JSON(fiber.Map{"ok": true})
	case fiber.MethodDelete:
		if t == "latest" {
			return badRequest(c, "latest stays, point it at another version")
		}

		gone, err := h.Runtime.Store.NPM.DeleteTag(c.Context(), req.Repo.ID, name, t)
		if err != nil {
			return response.Internal(c, err)
		}

		if !gone {
			return notFound(c)
		}

		return c.JSON(fiber.Map{"ok": true})
	}

	return notFound(c)
}

func badRequest(c fiber.Ctx, msg string) error {
	return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": msg})
}

// body is the request body, the stream a large one arrives as or the bytes of a small one.
func body(c fiber.Ctx) io.Reader {
	if c.Request().IsBodyStream() {
		return c.Request().BodyStream()
	}

	return bytes.NewReader(c.Body())
}
