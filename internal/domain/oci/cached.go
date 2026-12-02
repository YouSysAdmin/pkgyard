package oci

import (
	"io"
	"slices"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/response"
	"github.com/yousysadmin/pkgyard/internal/domain/repo"
	mirrormodel "github.com/yousysadmin/pkgyard/internal/models/mirror"
	repomodel "github.com/yousysadmin/pkgyard/internal/models/repo"
)

// cachedPath is a mirror's cached path taken apart: manifests, blobs or tags, the upstream's image, the reference.
func cachedPath(path string) (kind, image, ref string) {
	kind, rest, _ := strings.Cut(path, "/")
	if kind == "tags" {
		return kind, rest, ""
	}

	image, ref, found := strings.CutLast(rest, "/")
	if !found {
		return kind, rest, ""
	}

	return kind, image, ref
}

// parsed is what is read of a cached manifest.
type parsed struct {
	mediaType string
	blobs     []string
	children  []string
	platforms []string
}

// cachedImages lists what a mirror has cached, by image: the tags pulled with what each points at and pulls, when it
// was fetched and last pulled, and the bytes kept of each image.
func (h *Handler) cachedImages(c fiber.Ctx, r *repomodel.Repo) error {
	ctx := c.Context()
	entries, err := h.Runtime.Store.Mirror.Entries(ctx, r.ID, Format, "")
	if err != nil {
		return response.Internal(c, err)
	}

	sizes := map[string]map[string]int64{}
	byDigest := map[string]map[string]*mirrormodel.Entry{}
	var tags []*mirrormodel.Entry
	out := newImageList(repo.ImageBase(c, h.Runtime.Config, r))
	out.Cached = true

	for _, e := range entries {
		kind, image, ref := cachedPath(e.Path)
		if kind == "tags" {
			continue
		}

		out.add(image).Size += e.Size
		switch kind {
		case "blobs":
			if sizes[image] == nil {
				sizes[image] = map[string]int64{}
			}

			sizes[image][strings.TrimPrefix(ref, "sha256:")] = e.Size
		case "manifests":
			if byDigest[image] == nil {
				byDigest[image] = map[string]*mirrormodel.Entry{}
			}

			byDigest[image][e.BlobHash] = e
			if !strings.HasPrefix(ref, "sha256:") {
				tags = append(tags, e)
			}
		}
	}

	read := map[string]*parsed{}
	manifest := func(e *mirrormodel.Entry) *parsed {
		if p, ok := read[e.BlobHash]; ok {
			return p
		}

		p := h.readCached(c, e)
		read[e.BlobHash] = p

		return p
	}

	for _, e := range tags {
		_, image, tag := cachedPath(e.Path)
		p := manifest(e)
		size, seen := e.Size, map[string]bool{}
		count := func(q *parsed) {
			for _, b := range q.blobs {
				if !seen[b] {
					seen[b] = true
					size += sizes[image][b]
				}
			}
		}

		count(p)
		for _, child := range p.children {
			if ce := byDigest[image][child]; ce != nil {
				size += ce.Size
				count(manifest(ce))
			}
		}

		used := e.LastAccessAt
		img := out.add(image)
		img.Tags = append(img.Tags, TagInfo{Tag: tag, Digest: "sha256:" + e.BlobHash, MediaType: p.mediaType,
			Platforms: p.platforms, Size: size, UpdatedAt: e.FetchedAt, LastUsedAt: &used, Pinned: e.Pinned})
	}

	for i := range out.Images {
		out.Images[i].Manifests = len(byDigest[out.Images[i].Image])
		slices.SortFunc(out.Images[i].Tags, func(a, b TagInfo) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	}

	sortImages(out.Images)

	return response.Success(c, out.ImagesResponse)
}

// readCached reads a cached manifest's kind, blobs, the manifests an index names and their platforms, nothing of
// one that cannot be read.
func (h *Handler) readCached(c fiber.Ctx, e *mirrormodel.Entry) *parsed {
	p := &parsed{mediaType: e.Headers["Content-Type"], platforms: []string{}}
	body, _, err := h.Runtime.Blob.Open(c.Context(), e.BlobHash)
	if err != nil {
		return p
	}

	defer func() { _ = body.Close() }()

	raw, err := io.ReadAll(io.LimitReader(body, manifestLimit))
	var mb manifestBody
	if err != nil || response.Unmarshal(raw, &mb) != nil {
		return p
	}

	if mb.MediaType != "" {
		p.mediaType = mb.MediaType
	}

	if mb.Config != nil {
		p.blobs = append(p.blobs, strings.TrimPrefix(mb.Config.Digest, "sha256:"))
	}

	for _, l := range mb.Layers {
		p.blobs = append(p.blobs, strings.TrimPrefix(l.Digest, "sha256:"))
	}

	for _, m := range mb.Manifests {
		p.children = append(p.children, strings.TrimPrefix(m.Digest, "sha256:"))
		if pl := m.Platform; pl != nil && pl.OS != "unknown" && !slices.Contains(p.platforms, pl.String()) {
			p.platforms = append(p.platforms, pl.String())
		}
	}

	return p
}

// dropManifest makes a mirror forget a manifest of an image and the tags it had fetched pointing at it.
func (h *Handler) dropManifest(c fiber.Ctx, r *repomodel.Repo, image, hex string) error {
	entries, err := h.Runtime.Store.Mirror.Entries(c.Context(), r.ID, Format, "manifests/"+image+"/")
	if err != nil {
		return response.Internal(c, err)
	}

	paths := []string{"manifests/" + image + "/sha256:" + hex}
	for _, e := range entries {
		if e.BlobHash == hex {
			paths = append(paths, e.Path)
		}
	}

	return h.dropCached(c, r, paths, nil)
}

// dropImage makes a mirror forget an image: its tag list, manifests and blobs, never those of an image under it.
func (h *Handler) dropImage(c fiber.Ctx, r *repomodel.Repo, image string) error {
	if image == "" {
		return response.BadRequest(c, "name the image to drop, ?image=")
	}

	paths := []string{"tags/" + image}
	for _, prefix := range []string{"manifests/" + image + "/", "blobs/" + image + "/"} {
		entries, err := h.Runtime.Store.Mirror.Entries(c.Context(), r.ID, Format, prefix)
		if err != nil {
			return response.Internal(c, err)
		}

		for _, e := range entries {
			if _, of, _ := cachedPath(e.Path); of == image {
				paths = append(paths, e.Path)
			}
		}
	}

	return h.dropCached(c, r, paths, nil)
}

// dropCached drops cached paths and prefixes of a mirror, a 404 when there was nothing.
func (h *Handler) dropCached(c fiber.Ctx, r *repomodel.Repo, paths, prefixes []string) error {
	n, err := h.Runtime.Store.Mirror.DropEntries(c.Context(), r.ID, Format, paths, prefixes)
	if err != nil {
		return response.Internal(c, err)
	}

	if n == 0 {
		return response.NotFound(c, "the mirror has nothing of it cached")
	}

	return response.NoContent(c)
}
