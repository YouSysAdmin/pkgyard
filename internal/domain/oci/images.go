package oci

import (
	"slices"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/response"
	"github.com/yousysadmin/pkgyard/internal/domain/repo"
	ocimodel "github.com/yousysadmin/pkgyard/internal/models/oci"
	repomodel "github.com/yousysadmin/pkgyard/internal/models/repo"
)

// TagInfo is a tag as the console lists it: the manifest it points at, what kind, the platforms of an index, and the
// bytes it pulls, its blobs and those of the manifests an index names, each once.
type TagInfo struct {
	Tag       string    `json:"tag"`
	Digest    string    `json:"digest"`
	MediaType string    `json:"media_type"`
	Platforms []string  `json:"platforms"`
	Size      int64     `json:"size"`
	PushedBy  string    `json:"pushed_by"`
	UpdatedAt time.Time `json:"updated_at"`

	// LastUsedAt is when a mirror's tag was last pulled, nil for a tag pushed, and Pinned a tag a sync rule
	// fetched ahead, never evicted.
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	Pinned     bool       `json:"pinned,omitempty"`
}

// Image is an image of a repository: its path, "" for the repository itself, its name to pull by, its tags newest
// first, how many manifests it holds, untagged ones too, and the bytes of a mirror's image kept.
type Image struct {
	Image     string    `json:"image"`
	Reference string    `json:"reference"`
	Tags      []TagInfo `json:"tags"`
	Manifests int       `json:"manifests"`
	Size      int64     `json:"size"`
}

// ImagesResponse are a repository's images, those a mirror has cached for one with an upstream.
type ImagesResponse struct {
	Images []Image `json:"images"`
	Cached bool    `json:"cached"`
}

// Images lists an OCI repository's images with their tags.
func (h *Handler) Images(c fiber.Ctx) error {
	r, err := h.load(c)
	if err != nil {
		return err
	}

	ctx := c.Context()
	up, err := h.Runtime.Store.Mirror.Upstream(ctx, r.ID, Format)
	if err != nil {
		return response.Internal(c, err)
	}

	if up != nil {
		return h.cachedImages(c, r)
	}

	manifests, err := h.Runtime.Store.OCI.Manifests(ctx, r.ID)
	if err != nil {
		return response.Internal(c, err)
	}

	tags, err := h.Runtime.Store.OCI.TagList(ctx, r.ID, nil)
	if err != nil {
		return response.Internal(c, err)
	}

	sizes, err := h.Runtime.Store.OCI.BlobSizes(ctx, r.ID)
	if err != nil {
		return response.Internal(c, err)
	}

	byDigest := map[string]*ocimodel.Manifest{}
	count := map[string]int{}
	for _, m := range manifests {
		byDigest[m.Image+"\x00"+m.Digest] = m
		count[m.Image]++
	}

	out := newImageList(repo.ImageBase(c, h.Runtime.Config, r))
	for _, t := range tags {
		m := byDigest[t.Image+"\x00"+t.Digest]
		if m == nil {
			continue
		}

		img := out.add(t.Image)
		img.Tags = append(img.Tags, TagInfo{Tag: t.Tag, Digest: "sha256:" + m.Digest, MediaType: m.MediaType,
			Platforms: m.Platforms, Size: pullSize(m, byDigest, sizes), PushedBy: t.PushedBy, UpdatedAt: t.UpdatedAt})
	}

	// An image whose manifests are all untagged is listed too, it is pulled by digest.
	for _, m := range manifests {
		out.add(m.Image)
	}

	for i := range out.Images {
		out.Images[i].Manifests = count[out.Images[i].Image]
		seen := map[string]bool{}
		for _, m := range manifests {
			if m.Image != out.Images[i].Image {
				continue
			}

			out.Images[i].Size += m.Size
			for _, b := range m.Blobs {
				if !seen[b] {
					seen[b] = true
					out.Images[i].Size += sizes[b]
				}
			}
		}
	}

	sortImages(out.Images)

	return response.Success(c, out.ImagesResponse)
}

func sortImages(images []Image) {
	slices.SortFunc(images, func(a, b Image) int { return strings.Compare(a.Image, b.Image) })
}

// imageList builds an ImagesResponse, an image added once, the first time it is named.
type imageList struct {
	ImagesResponse

	base  string
	index map[string]int
}

func newImageList(base string) *imageList {
	return &imageList{Images: []Image{}, base: base, index: map[string]int{}}
}

// add is the image of a path, listed now when it was not yet. Its reference is the repository's for "".
func (l *imageList) add(image string) *Image {
	i, ok := l.index[image]
	if !ok {
		ref := l.base
		if image != "" {
			ref += "/" + image
		}

		l.Images = append(l.Images, Image{Image: image, Reference: ref, Tags: []TagInfo{}})
		i = len(l.Images) - 1
		l.index[image] = i
	}

	return &l.Images[i]
}

// pullSize is what pulling a manifest fetches: it, its blobs, and for an index every manifest it names with theirs,
// each blob once.
func pullSize(m *ocimodel.Manifest, byDigest map[string]*ocimodel.Manifest, sizes map[string]int64) int64 {
	seen := map[string]bool{}
	total := m.Size
	add := func(n *ocimodel.Manifest) {
		for _, b := range n.Blobs {
			if !seen[b] {
				seen[b] = true
				total += sizes[b]
			}
		}
	}

	add(m)
	for _, child := range m.Children {
		if n := byDigest[m.Image+"\x00"+child]; n != nil {
			total += n.Size
			add(n)
		}
	}

	return total
}

// DeleteTag removes a tag of an image, ?image= and ?tag=, the manifest kept. A mirror forgets the tag, asking the
// upstream for it again at the next pull.
func (h *Handler) DeleteTag(c fiber.Ctx) error {
	r, err := h.load(c)
	if err != nil {
		return err
	}

	if up, err := h.mirrorOf(c, r); err != nil || up {
		if err != nil {
			return err
		}

		return h.dropCached(c, r, []string{"manifests/" + c.Query("image") + "/" + c.Query("tag")}, nil)
	}

	gone, err := h.Runtime.Store.OCI.DeleteTag(c.Context(), r.ID, c.Query("image"), c.Query("tag"))
	if err != nil {
		return response.Internal(c, err)
	}

	if !gone {
		return response.NotFound(c, "the image has no such tag")
	}

	return response.NoContent(c)
}

// DeleteManifest removes a manifest of an image, ?image= and ?digest=, with every tag on it.
func (h *Handler) DeleteManifest(c fiber.Ctx) error {
	r, err := h.load(c)
	if err != nil {
		return err
	}

	hex, ok := digestHex(c.Query("digest"))
	if !ok {
		return response.BadRequest(c, "digest is sha256:<hex>")
	}

	if up, err := h.mirrorOf(c, r); err != nil || up {
		if err != nil {
			return err
		}

		return h.dropManifest(c, r, c.Query("image"), hex)
	}

	gone, err := h.Runtime.Store.OCI.DeleteManifest(c.Context(), r.ID, c.Query("image"), hex)
	if err != nil {
		return response.Internal(c, err)
	}

	if !gone {
		return response.NotFound(c, "the image has no such manifest")
	}

	return response.NoContent(c)
}

// DeleteImage removes an image, ?image=: every manifest and tag of it, or what a mirror cached of it. Blobs no image
// names any more are collected later.
func (h *Handler) DeleteImage(c fiber.Ctx) error {
	r, err := h.load(c)
	if err != nil {
		return err
	}

	image := c.Query("image")
	if up, err := h.mirrorOf(c, r); err != nil || up {
		if err != nil {
			return err
		}

		return h.dropImage(c, r, image)
	}

	n, err := h.Runtime.Store.OCI.DeleteImage(c.Context(), r.ID, image)
	if err != nil {
		return response.Internal(c, err)
	}

	if n == 0 {
		return response.NotFound(c, "the repository has no such image")
	}

	return response.NoContent(c)
}

// mirrorOf reports whether the repository mirrors an upstream, the failure answered.
func (h *Handler) mirrorOf(c fiber.Ctx, r *repomodel.Repo) (bool, error) {
	up, err := h.Runtime.Store.Mirror.Upstream(c.Context(), r.ID, Format)
	if err != nil {
		return false, response.Internal(c, err)
	}

	return up != nil, nil
}

// load reads the OCI repository :repo names, refusing one of another type.
func (h *Handler) load(c fiber.Ctx) (*repomodel.Repo, error) {
	r, err := repo.Load(c, h.Runtime.Store, c.Params("repo"))
	if err != nil {
		return nil, err
	}

	if r.Type != repomodel.OCI {
		return nil, response.BadRequest(c, "images are an OCI repository's")
	}

	return r, nil
}
