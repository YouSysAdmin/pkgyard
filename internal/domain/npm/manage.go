package npm

import (
	"bytes"
	"compress/gzip"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/limitio"
	"github.com/yousysadmin/pkgyard/internal/core/response"
	"github.com/yousysadmin/pkgyard/internal/domain"
	"github.com/yousysadmin/pkgyard/internal/domain/pkg"
	"github.com/yousysadmin/pkgyard/internal/domain/store"
	"github.com/yousysadmin/pkgyard/internal/jsonnum"
	repomodel "github.com/yousysadmin/pkgyard/internal/models/repo"
)

// auditLimit bounds the body npm audit sends, a list of names and versions.
const auditLimit = 16 << 20

// deleter checks the caller may delete from the registry, answering npm's 401 when not.
func deleter(c fiber.Ctx, req Request) (bool, error) {
	rc, ok, err := req.Access(domain.NeedDelete)
	if err != nil {
		return false, response.Internal(c, err)
	}

	if !ok || rc == nil {
		return false, unauthorized(c)
	}

	return true, nil
}

// revConflict answers a write against a document read before it changed, as the registry does: npm reads it again.
func revConflict(c fiber.Ctx) error {
	return c.Status(fiber.StatusConflict).JSON(fiber.Map{"error": "the document changed since it was read, " +
		"read it again"})
}

// rewrite takes the document npm unpublish writes back against the revision it read: the versions it no longer
// lists are removed, with their tarballs, and its dist-tags are those kept. Everything is checked before the first
// write, a version published since the read is never removed by it.
func (h *Handler) rewrite(c fiber.Ctx, req Request, name, revision string) error {
	if ok, err := deleter(c, req); !ok {
		return err
	}

	raw, err := limitio.ReadAll(response.Body(c), auditLimit)
	if errors.Is(err, limitio.ErrTooLarge) {
		return response.Coded(c, fiber.StatusRequestEntityTooLarge, "the document is larger than the registry takes")
	}

	if err != nil {
		return response.Internal(c, err)
	}

	var doc struct {
		Rev      string            `json:"_rev"`
		Versions map[string]any    `json:"versions"`
		DistTags map[string]string `json:"dist-tags"`
	}
	if err := response.Unmarshal(raw, &doc); err != nil {
		return badRequest(c, "the body is the document npm writes back: "+err.Error())
	}

	if doc.Versions == nil {
		return badRequest(c, "the document written back lists the versions kept")
	}

	held, err := h.Runtime.Store.Package.Named(c.Context(), req.Repo.ID, Format, name)
	if err != nil {
		return response.Internal(c, err)
	}

	if len(held) == 0 {
		return notFound(c)
	}

	if revision == "" {
		revision = doc.Rev
	}

	if revision != rev(held) {
		return revConflict(c)
	}

	var gone []*repomodel.Package
	kept := map[string]bool{}
	for _, p := range held {
		if _, ok := doc.Versions[p.Version]; ok {
			kept[p.Version] = true
		} else {
			gone = append(gone, p)
		}
	}

	if len(kept) == 0 {
		return badRequest(c, "every version unpublished is a DELETE of the package")
	}

	for t, v := range doc.DistTags {
		if !tag.MatchString(t) {
			return badRequest(c, fmt.Sprintf("%q is not a dist-tag", t))
		}

		if !kept[v] {
			return badRequest(c, fmt.Sprintf("the dist-tag %s names %s, which is not kept", t, v))
		}
	}

	tags, err := h.Runtime.Store.NPM.Tags(c.Context(), req.Repo.ID, name)
	if err != nil {
		return response.Internal(c, err)
	}

	for _, p := range gone {
		if err := h.remove(c, req.Repo, p); err != nil {
			return err
		}
	}

	for t := range tags {
		if _, ok := doc.DistTags[t]; !ok {
			if _, err := h.Runtime.Store.NPM.DeleteTag(c.Context(), req.Repo.ID, name, t); err != nil {
				return response.Internal(c, err)
			}
		}
	}

	for t, v := range doc.DistTags {
		if tags[t] == v {
			continue
		}

		if err := h.Runtime.Store.NPM.SetTag(c.Context(), req.Repo.ID, name, t, v); err != nil {
			return response.Internal(c, err)
		}
	}

	return c.JSON(fiber.Map{"ok": true, "id": name})
}

// removeTarball takes the last step of npm unpublish of a version: its tarball, gone already when the version is.
func (h *Handler) removeTarball(c fiber.Ctx, req Request, name, file string) error {
	if ok, err := deleter(c, req); !ok {
		return err
	}

	p, err := h.Runtime.Store.Package.AtPath(c.Context(), req.Repo.ID, Format, name+"/-/"+file)
	if err != nil {
		return response.Internal(c, err)
	}

	if p != nil {
		if err := h.remove(c, req.Repo, p); err != nil {
			return err
		}
	}

	return c.JSON(fiber.Map{"ok": true})
}

// removeAll takes npm unpublish of a whole package, or of its last version, against the revision it read: every
// version and tag goes.
func (h *Handler) removeAll(c fiber.Ctx, req Request, name, revision string) error {
	if ok, err := deleter(c, req); !ok {
		return err
	}

	held, err := h.Runtime.Store.Package.Named(c.Context(), req.Repo.ID, Format, name)
	if err != nil {
		return response.Internal(c, err)
	}

	if len(held) == 0 {
		return notFound(c)
	}

	if revision != rev(held) {
		return revConflict(c)
	}

	for _, p := range held {
		if err := h.remove(c, req.Repo, p); err != nil {
			return err
		}
	}

	if err := h.Runtime.Store.NPM.DeleteTags(c.Context(), req.Repo.ID, name); err != nil {
		return response.Internal(c, err)
	}

	return c.JSON(fiber.Map{"ok": true})
}

// remove deletes a version, its tarball left to the blob sweep, and tells of it.
func (h *Handler) remove(c fiber.Ctx, r *repomodel.Repo, p *repomodel.Package) error {
	if err := h.Runtime.Store.Package.Delete(c.Context(), p.ID); err != nil {
		return response.Internal(c, err)
	}

	pkg.Publish(h.Runtime, pkg.EventDeleted, r, p, nil)

	return nil
}

// searchObject is one result of npm search, as the registry answers it.
type searchObject struct {
	Package struct {
		Name        string            `json:"name"`
		Version     string            `json:"version"`
		Description string            `json:"description"`
		Date        string            `json:"date"`
		Links       map[string]string `json:"links"`
		Keywords    []string          `json:"keywords"`
		Publisher   map[string]string `json:"publisher"`
		Maintainers []map[string]any  `json:"maintainers"`
	} `json:"package"`
	Score struct {
		Final  float64            `json:"final"`
		Detail map[string]float64 `json:"detail"`
	} `json:"score"`
	SearchScore float64 `json:"searchScore"`
}

// search answers npm search: the packages held whose name has the text, newest version each, then with an upstream
// its results, less the names held or private.
func (h *Handler) search(c fiber.Ctx, req Request) error {
	text := strings.TrimSpace(c.Query("text"))
	size, _ := strconv.Atoi(c.Query("size", "20"))
	size = min(max(size, 1), 250)

	list, _, err := h.Runtime.Store.Package.List(c.Context(), store.PackageFilter{RepoID: req.Repo.ID, Format: Format,
		Name: text}, 1000, 0)
	if err != nil {
		return response.Internal(c, err)
	}

	objects := []searchObject{}
	seen := map[string]bool{}
	for _, p := range list {
		if seen[p.Name] {
			continue
		}

		seen[p.Name] = true
		var o searchObject
		o.Package.Name, o.Package.Version, o.Package.Description = p.Name, p.Version, p.Summary
		o.Package.Date, o.Package.Links = p.CreatedAt.UTC().Format(time.RFC3339), map[string]string{}
		o.Package.Keywords, o.Package.Maintainers = []string{}, []map[string]any{}
		o.Package.Publisher = map[string]string{"username": p.UploadedBy}
		o.Score.Final, o.Score.Detail, o.SearchScore = 1, map[string]float64{"quality": 1, "popularity": 1, "maintenance": 1}, 1
		objects = append(objects, o)
	}

	// A held or private name is not told to the upstream.
	if up, err := h.upstream(c.Context(), req.Repo, "", false); err == nil && up != nil && len(objects) < size &&
		!seen[text] && !up.IsPrivate(text) {
		q := url.Values{"text": {text}, "size": {strconv.Itoa(size)}}
		resp, err := h.Mirror.Forward(c.Context(), up, fiber.MethodGet, "-/v1/search?"+q.Encode(), nil,
			map[string]string{"Accept": fiber.MIMEApplicationJSON})
		if err == nil {
			var found struct {
				Objects []searchObject `json:"objects"`
			}
			raw, _ := limitio.ReadAll(resp.Body, auditLimit)
			_ = resp.Body.Close()
			if resp.StatusCode == fiber.StatusOK && jsonnum.Unmarshal(raw, &found) == nil {
				for _, o := range found.Objects {
					if o.Package.Keywords == nil {
						o.Package.Keywords = []string{}
					}

					if o.Package.Maintainers == nil {
						o.Package.Maintainers = []map[string]any{}
					}

					if !seen[o.Package.Name] && !up.IsPrivate(o.Package.Name) {
						seen[o.Package.Name] = true
						objects = append(objects, o)
					}
				}
			}
		}
	}

	objects = objects[:min(len(objects), size)]

	return c.JSON(fiber.Map{"objects": objects, "total": len(objects), "time": time.Now().UTC().Format(time.RFC3339)})
}

// audit passes npm audit's bulk request to the upstream through its proxy, the names held and the private ones taken
// out first: they are the projects' own, the upstream knows nothing of them and is not told of them either.
func (h *Handler) audit(c fiber.Ctx, req Request) error {
	if !req.Repo.Public() {
		rc, ok, err := req.Access(domain.NeedRead)
		if err != nil {
			return response.Internal(c, err)
		}

		if !ok || rc == nil {
			return unauthorized(c)
		}
	}

	up, err := h.upstream(c.Context(), req.Repo, "", false)
	if err != nil {
		return response.Internal(c, err)
	}

	if up == nil {
		return notFound(c)
	}

	raw, err := limitio.ReadAll(response.Body(c), auditLimit)
	if err != nil {
		return badRequest(c, "the audit request is larger than the registry takes")
	}

	if c.Get(fiber.HeaderContentEncoding) == "gzip" {
		z, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return badRequest(c, "the audit request is not gzip")
		}

		if raw, err = limitio.ReadAll(z, auditLimit); err != nil {
			return badRequest(c, "the audit request is larger than the registry takes")
		}
	}

	var asked map[string]jsontext.Value
	if err := response.Unmarshal(raw, &asked); err != nil {
		return badRequest(c, "the audit request is not the names and versions npm sends")
	}

	held, err := h.Runtime.Store.Package.Names(c.Context(), req.Repo.ID, Format, slices.Collect(maps.Keys(asked)))
	if err != nil {
		return response.Internal(c, err)
	}

	for _, name := range held {
		delete(asked, name)
	}

	maps.DeleteFunc(asked, func(name string, _ jsontext.Value) bool { return up.IsPrivate(name) })

	out, err := jsonnum.Marshal(asked)
	if err != nil {
		return response.Internal(c, err)
	}

	resp, err := h.Mirror.Forward(c.Context(), up, fiber.MethodPost, "-/npm/v1/security/advisories/bulk",
		bytes.NewReader(out), map[string]string{"Content-Type": fiber.MIMEApplicationJSON, "Accept": c.Get(fiber.HeaderAccept)})
	if err != nil {
		return response.Coded(c, fiber.StatusBadGateway, h.Mirror.Failed("-/npm/v1/security/advisories/bulk", err))
	}

	defer func() { _ = resp.Body.Close() }()

	answer, err := limitio.ReadAll(resp.Body, auditLimit)
	if err != nil {
		return response.Coded(c, fiber.StatusBadGateway, "the upstream's answer is larger than the registry takes")
	}

	c.Set(fiber.HeaderContentType, resp.Header.Get(fiber.HeaderContentType))

	return c.Status(resp.StatusCode).Send(answer)
}
