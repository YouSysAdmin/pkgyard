package oci

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/blob"
	"github.com/yousysadmin/pkgyard/internal/core/eventbus"
	"github.com/yousysadmin/pkgyard/internal/core/limitio"
	"github.com/yousysadmin/pkgyard/internal/core/metrics"
	"github.com/yousysadmin/pkgyard/internal/core/response"
	ocimodel "github.com/yousysadmin/pkgyard/internal/models/oci"
)

// descriptor is what a manifest says of a blob or another manifest.
type descriptor struct {
	MediaType    string    `json:"mediaType"`
	Digest       string    `json:"digest"`
	Size         int64     `json:"size"`
	ArtifactType string    `json:"artifactType,omitempty"`
	URLs         []string  `json:"urls,omitempty"`
	Platform     *platform `json:"platform,omitempty"`
}

// platform is what an index says a manifest runs on.
type platform struct {
	OS           string `json:"os"`
	Architecture string `json:"architecture"`
	Variant      string `json:"variant,omitempty"`
}

// String is the platform as os/arch, or os/arch/variant when it has one.
func (p platform) String() string {
	s := p.OS + "/" + p.Architecture
	if p.Variant != "" {
		s += "/" + p.Variant
	}

	return s
}

// manifestBody is what is read of a manifest or an index.
type manifestBody struct {
	SchemaVersion int          `json:"schemaVersion"`
	MediaType     string       `json:"mediaType"`
	ArtifactType  string       `json:"artifactType"`
	Config        *descriptor  `json:"config"`
	Layers        []descriptor `json:"layers"`
	Manifests     []descriptor `json:"manifests"`
	Subject       *descriptor  `json:"subject"`
}

// resolve reads the manifest a reference names, a tag or a digest, nil when the image has none.
func (h *Handler) resolve(c fiber.Ctx, req Request) (*ocimodel.Manifest, error) {
	if hex, ok := digestHex(req.Path.Ref); ok {
		return h.Runtime.Store.OCI.Manifest(c.Context(), req.Repo.ID, req.Path.Image, hex)
	}

	if !tagName.MatchString(req.Path.Ref) {
		return nil, nil
	}

	return h.Runtime.Store.OCI.Tagged(c.Context(), req.Repo.ID, req.Path.Image, req.Path.Ref)
}

// getManifest answers a manifest by tag or digest, as it was pushed.
func (h *Handler) getManifest(c fiber.Ctx, req Request) error {
	m, err := h.resolve(c, req)
	if err != nil {
		return response.Internal(c, err)
	}

	if m == nil {
		return Fail(c, fiber.StatusNotFound, "MANIFEST_UNKNOWN", "the image has no such manifest")
	}

	c.Set(fiber.HeaderContentType, m.MediaType)
	c.Set("Docker-Content-Digest", "sha256:"+m.Digest)
	c.Set(fiber.HeaderETag, `"sha256:`+m.Digest+`"`)
	_, byDigest := digestHex(req.Path.Ref)
	if byDigest {
		c.Set(fiber.HeaderCacheControl, response.CacheByDigest(req.Repo.Public()))
	} else {
		c.Set(fiber.HeaderCacheControl, response.CacheControl(req.Repo.Public(), false))
	}

	if c.Method() == fiber.MethodHead {
		return response.Head(c, m.Size)
	}

	body, n, err := h.Runtime.Blob.Open(c.Context(), m.Digest)
	if errors.Is(err, blob.ErrNotFound) {
		return Fail(c, fiber.StatusNotFound, "MANIFEST_UNKNOWN", "the manifest's bytes are gone from the store")
	}

	if err != nil {
		return response.Internal(c, err)
	}

	return c.SendStream(body, int(n))
}

// putManifest takes a manifest: every blob it names held by the repository, every manifest an index names held by
// the image, its digest the one it is pushed by when that is a digest. A tag is pointed at it.
func (h *Handler) putManifest(c fiber.Ctx, req Request) error {
	rc, err := h.writer(c, req)
	if err != nil {
		return err
	}

	ctx := c.Context()
	raw, err := limitio.ReadAll(response.Body(c), manifestLimit)
	if err != nil {
		return Fail(c, fiber.StatusRequestEntityTooLarge, "MANIFEST_INVALID", "the manifest is larger than 4 MiB")
	}

	sum := sha256.Sum256(raw)
	digest := hex.EncodeToString(sum[:])
	tag := ""
	if want, ok := digestHex(req.Path.Ref); ok {
		if want != digest {
			return Fail(c, fiber.StatusBadRequest, "DIGEST_INVALID", "the manifest is not what its digest says")
		}
	} else if tagName.MatchString(req.Path.Ref) {
		tag = req.Path.Ref
	} else {
		return Fail(c, fiber.StatusBadRequest, "TAG_INVALID", "a tag is letters, digits and . _ -, at most 128")
	}

	var mb manifestBody
	if err := response.Unmarshal(raw, &mb); err != nil {
		return Fail(c, fiber.StatusBadRequest, "MANIFEST_INVALID", "the manifest is not JSON: "+err.Error())
	}

	mediaType := mb.MediaType
	if ct, _, _ := strings.Cut(c.Get(fiber.HeaderContentType), ";"); ct != "" && mediaType == "" {
		mediaType = strings.TrimSpace(ct)
	}

	m := &ocimodel.Manifest{RepoID: req.Repo.ID, Image: req.Path.Image, Digest: digest, MediaType: mediaType,
		ArtifactType: mb.ArtifactType, Size: int64(len(raw)), Blobs: []string{}, Children: []string{},
		Platforms: []string{}, PushedBy: rc.User.Email, CreatedAt: time.Now().UTC()}
	switch mediaType {
	case MediaOCIManifest, MediaDockerManifest:
		if mb.Config == nil {
			return Fail(c, fiber.StatusBadRequest, "MANIFEST_INVALID", "an image manifest names its config")
		}

		m.ArtifactType = cmp.Or(m.ArtifactType, mb.Config.MediaType)

		for _, d := range append([]descriptor{*mb.Config}, mb.Layers...) {
			// A layer kept elsewhere, as a Windows base layer, is not pushed.
			if len(d.URLs) > 0 {
				continue
			}

			hex, ok := digestHex(d.Digest)
			if !ok {
				return Fail(c, fiber.StatusBadRequest, "MANIFEST_INVALID", "a blob's digest is not sha256: "+d.Digest)
			}

			if !slices.Contains(m.Blobs, hex) {
				m.Blobs = append(m.Blobs, hex)
			}
		}

		missing, err := h.Runtime.Store.OCI.Unlinked(ctx, req.Repo.ID, m.Blobs)
		if err != nil {
			return response.Internal(c, err)
		}

		if len(missing) > 0 {
			return Fail(c, fiber.StatusBadRequest, "MANIFEST_BLOB_UNKNOWN", "the repository has no blob sha256:"+
				missing[0]+", push it first")
		}
	case MediaOCIIndex, MediaDockerList:
		for _, d := range mb.Manifests {
			hex, ok := digestHex(d.Digest)
			if !ok {
				return Fail(c, fiber.StatusBadRequest, "MANIFEST_INVALID", "a manifest's digest is not sha256: "+d.Digest)
			}

			m.Children = append(m.Children, hex)
			if p := d.Platform; p != nil && !slices.Contains(m.Platforms, p.String()) {
				m.Platforms = append(m.Platforms, p.String())
			}
		}

		missing, err := h.Runtime.Store.OCI.Missing(ctx, req.Repo.ID, req.Path.Image, m.Children)
		if err != nil {
			return response.Internal(c, err)
		}

		if len(missing) > 0 {
			return Fail(c, fiber.StatusBadRequest, "MANIFEST_BLOB_UNKNOWN", "the image has no manifest sha256:"+
				missing[0]+", push it first")
		}
	default:
		return Fail(c, fiber.StatusUnsupportedMediaType, "MANIFEST_INVALID",
			fmt.Sprintf("a manifest is an OCI or Docker image manifest or index, not %q", mediaType))
	}

	if mb.Subject != nil {
		if s, ok := digestHex(mb.Subject.Digest); ok {
			m.Subject = s
		}
	}

	if _, _, err := h.Runtime.Blob.Put(ctx, bytes.NewReader(raw)); err != nil {
		return response.Internal(c, err)
	}

	if err := h.Runtime.Store.OCI.PutManifest(ctx, m, tag); err != nil {
		return response.Internal(c, err)
	}

	metrics.PackagesUploaded.Add(Format)
	version := cmp.Or(tag, "sha256:"+digest)

	h.event("package.uploaded", req, version, m)

	c.Set(fiber.HeaderLocation, prefix(req)+"/manifests/sha256:"+digest)
	c.Set("Docker-Content-Digest", "sha256:"+digest)
	if m.Subject != "" {
		c.Set("OCI-Subject", "sha256:"+m.Subject)
	}

	return response.Empty(c, fiber.StatusCreated)
}

// deleteManifest removes a manifest by digest, with its tags, or a tag alone.
func (h *Handler) deleteManifest(c fiber.Ctx, req Request) error {
	if _, err := h.deleter(c, req); err != nil {
		return err
	}

	m, err := h.resolve(c, req)
	if err != nil {
		return response.Internal(c, err)
	}

	if m == nil {
		return Fail(c, fiber.StatusNotFound, "MANIFEST_UNKNOWN", "the image has no such manifest")
	}

	if _, byDigest := digestHex(req.Path.Ref); byDigest {
		_, err = h.Runtime.Store.OCI.DeleteManifest(c.Context(), req.Repo.ID, req.Path.Image, m.Digest)
	} else {
		_, err = h.Runtime.Store.OCI.DeleteTag(c.Context(), req.Repo.ID, req.Path.Image, req.Path.Ref)
	}

	if err != nil {
		return response.Internal(c, err)
	}

	h.event("package.deleted", req, req.Path.Ref, m)

	return response.Empty(c, fiber.StatusAccepted)
}

// tags lists an image's tags, n at a time after last when asked, a Link to the next page when there may be one.
func (h *Handler) tags(c fiber.Ctx, req Request) error {
	n, _ := strconv.Atoi(c.Query("n"))
	n = max(n, 0)
	last := c.Query("last")
	list, err := h.Runtime.Store.OCI.Tags(c.Context(), req.Repo.ID, req.Path.Image, last, n)
	if err != nil {
		return response.Internal(c, err)
	}

	if n > 0 && len(list) == n {
		next := url.Values{"n": {strconv.Itoa(n)}, "last": {list[len(list)-1]}}
		c.Set(fiber.HeaderLink, fmt.Sprintf(`<%s/tags/list?%s>; rel="next"`, prefix(req), next.Encode()))
	}

	return h.tagList(c, req, list)
}

// tagList answers a tag list under the name the client asked by.
func (h *Handler) tagList(c fiber.Ctx, req Request, list []string) error {
	if list == nil {
		list = []string{}
	}

	body, err := response.Marshal(struct {
		Name string   `json:"name"`
		Tags []string `json:"tags"`
	}{req.Path.Name, list})
	if err != nil {
		return response.Internal(c, err)
	}

	c.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)

	return c.Send(body)
}

// referrers answers the manifests that refer to a digest, its signatures and SBOMs, as an index, filtered by
// artifactType when asked.
func (h *Handler) referrers(c fiber.Ctx, req Request) error {
	hex, ok := digestHex(req.Path.Ref)
	if !ok {
		return Fail(c, fiber.StatusBadRequest, "DIGEST_INVALID", "a digest is sha256:<hex>")
	}

	list, err := h.Runtime.Store.OCI.Referrers(c.Context(), req.Repo.ID, req.Path.Image, hex)
	if err != nil {
		return response.Internal(c, err)
	}

	return h.referrersOf(c, list, c.Query("artifactType"))
}

// referrersOf answers manifests as the referrers API's index, those of want alone when it is not empty.
func (h *Handler) referrersOf(c fiber.Ctx, list []*ocimodel.Manifest, want string) error {
	manifests := []descriptor{}
	for _, m := range list {
		if want != "" && m.ArtifactType != want {
			continue
		}

		manifests = append(manifests, descriptor{MediaType: m.MediaType, Digest: "sha256:" + m.Digest, Size: m.Size,
			ArtifactType: m.ArtifactType})
	}

	if want != "" {
		c.Set("OCI-Filters-Applied", "artifactType")
	}

	body, err := response.Marshal(struct {
		SchemaVersion int          `json:"schemaVersion"`
		MediaType     string       `json:"mediaType"`
		Manifests     []descriptor `json:"manifests"`
	}{2, MediaOCIIndex, manifests})
	if err != nil {
		return response.Internal(c, err)
	}

	c.Set(fiber.HeaderContentType, MediaOCIIndex)

	return c.Send(body)
}

// event tells the webhooks a tag or a manifest was pushed or removed, the image as the package's name.
func (h *Handler) event(kind string, req Request, version string, m *ocimodel.Manifest) {
	r := req.Repo
	h.Runtime.Events.Publish(eventbus.Event{Type: kind, RepoID: r.ID, Repo: r.Name, ProjectID: r.ProjectID,
		Payload: map[string]any{"id": m.Digest, "name": req.Path.Name, "version": version, "arch": "",
			"format": Format, "dist": "", "component": "", "path": req.Path.Image, "sha256": m.Digest,
			"size": m.Size}})
}
