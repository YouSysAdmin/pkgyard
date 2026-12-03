package oci

import (
	"errors"
	"net/url"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/response"
	"github.com/yousysadmin/pkgyard/internal/domain/mirror"
	mirrormodel "github.com/yousysadmin/pkgyard/internal/models/mirror"
)

// dockerHub is the host of Docker Hub's registry, whose own images are named library/<name> in its API.
const dockerHub = "registry-1.docker.io"

// upstreamImage is the image's name at the upstream: Docker Hub's own images under library/ when named without it.
func upstreamImage(up *mirrormodel.Upstream, image string) string {
	if u, err := url.Parse(up.URL); err == nil && u.Host == dockerHub && image != "" && !strings.Contains(image, "/") {
		return "library/" + image
	}

	return image
}

// mirrored answers a request of a repository that mirrors a registry: manifests, blobs and tags read through the
// mirror's cache, each blob and each manifest by digest checked against it, nothing pushed.
func (h *Handler) mirrored(c fiber.Ctx, req Request) error {
	if c.Method() != fiber.MethodGet && c.Method() != fiber.MethodHead {
		return Fail(c, fiber.StatusMethodNotAllowed, "UNSUPPORTED", "the repository mirrors "+req.Upstream.URL+
			", images are pushed to an OCI repository of its own")
	}

	image := upstreamImage(req.Upstream, req.Path.Image)
	if image == "" {
		return Fail(c, fiber.StatusNotFound, "NAME_UNKNOWN", "a mirror's image is named after the repository, "+
			"as "+req.Path.Name+"/library/nginx")
	}

	public := req.Repo.Public()
	switch req.Path.Kind {
	case KindManifest:
		if _, isDigest := digestHex(req.Path.Ref); !isDigest && !tagName.MatchString(req.Path.Ref) {
			return Fail(c, fiber.StatusNotFound, "MANIFEST_UNKNOWN", "no such manifest")
		}

		e, err := h.fetch(c, req, "manifests/"+image+"/"+req.Path.Ref, "MANIFEST_UNKNOWN")
		if err != nil {
			return err
		}

		// A manifest asked for by a tag is kept by its digest too, as the client asks for it next.
		if _, isDigest := digestHex(req.Path.Ref); !isDigest {
			if err := h.Mirror.Alias(c.Context(), req.Upstream, e, "manifests/"+image+"/sha256:"+e.BlobHash); err != nil {
				return response.Internal(c, err)
			}
		}

		// The manifest's digest is that of its bytes, whatever the upstream said.
		c.Set("Docker-Content-Digest", "sha256:"+e.BlobHash)

		return h.Mirror.Answer(c, e, public)
	case KindBlob:
		if _, ok := digestHex(req.Path.Ref); !ok {
			return Fail(c, fiber.StatusBadRequest, "DIGEST_INVALID", "a digest is sha256:<hex>")
		}

		e, err := h.fetch(c, req, "blobs/"+image+"/"+req.Path.Ref, "BLOB_UNKNOWN")
		if err != nil {
			return err
		}

		c.Set("Docker-Content-Digest", req.Path.Ref)

		return h.Mirror.Answer(c, e, public)
	case KindTags:
		return h.mirroredTags(c, req, image)
	case KindReferrers:
		return h.referrersOf(c, nil, "")
	}

	return Fail(c, fiber.StatusMethodNotAllowed, "UNSUPPORTED", "the repository mirrors "+req.Upstream.URL+
		", images are pushed to an OCI repository of its own")
}

// fetch reads a path through the mirror: a 404 for what the upstream does not have, a 502 while it does not answer
// and nothing is kept, and an entry of a digest the path names checked to be of that digest.
func (h *Handler) fetch(c fiber.Ctx, req Request, path, unknown string) (*mirrormodel.Entry, error) {
	e, err := h.Mirror.Get(c.Context(), req.Upstream, path)
	if err != nil {
		return nil, h.fetchFailed(c, err, unknown)
	}

	if e.Status != fiber.StatusOK {
		return nil, h.fetchFailed(c, mirror.ErrNotListed, unknown)
	}

	if hex, ok := digestHex(req.Path.Ref); ok && e.BlobHash != hex {
		return nil, Fail(c, fiber.StatusBadGateway, "DIGEST_INVALID", "the upstream sent something else than "+
			req.Path.Ref)
	}

	return e, nil
}

// fetchFailed answers a path the mirror could not read: a 404 of the unknown code for what the upstream does not
// have, a 502 while it does not answer and nothing is kept.
func (h *Handler) fetchFailed(c fiber.Ctx, err error, unknown string) error {
	switch {
	case errors.Is(err, mirror.ErrNotListed):
		return Fail(c, fiber.StatusNotFound, unknown, "the upstream has no such "+strings.ToLower(
			strings.TrimSuffix(unknown, "_UNKNOWN")))
	case errors.Is(err, mirror.ErrUpstream):
		return Fail(c, fiber.StatusBadGateway, "UNAVAILABLE", h.Mirror.Failed(c.Path(), err))
	}

	return response.Internal(c, err)
}

// mirroredTags answers the upstream's tag list of the image, named as the client named it.
func (h *Handler) mirroredTags(c fiber.Ctx, req Request, image string) error {
	_, raw, err := h.Mirror.Read(c.Context(), req.Upstream, "tags/"+image, readMax)
	if err != nil {
		return h.fetchFailed(c, err, "NAME_UNKNOWN")
	}

	var list struct {
		Tags []string `json:"tags"`
	}
	if err := response.Unmarshal(raw, &list); err != nil {
		return Fail(c, fiber.StatusBadGateway, "UNAVAILABLE", "the upstream's tag list: "+err.Error())
	}

	return h.tagList(c, req, list.Tags)
}
