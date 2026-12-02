package oci

import (
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/blob"
	"github.com/yousysadmin/pkgyard/internal/core/ids"
	"github.com/yousysadmin/pkgyard/internal/core/response"
	"github.com/yousysadmin/pkgyard/internal/domain/mirror"
	ocimodel "github.com/yousysadmin/pkgyard/internal/models/oci"
)

// getBlob answers a blob the repository holds: its bytes, a range of them, or from the bucket by a presigned URL.
func (h *Handler) getBlob(c fiber.Ctx, req Request) error {
	hex, ok := digestHex(req.Path.Ref)
	if !ok {
		return Fail(c, fiber.StatusBadRequest, "DIGEST_INVALID", "a digest is sha256:<hex>")
	}

	size, ok, err := h.Runtime.Store.OCI.BlobSize(c.Context(), req.Repo.ID, hex)
	if err != nil {
		return response.Internal(c, err)
	}

	if !ok {
		return Fail(c, fiber.StatusNotFound, "BLOB_UNKNOWN", "the repository has no such blob")
	}

	c.Set("Docker-Content-Digest", req.Path.Ref)
	c.Set(fiber.HeaderETag, `"`+req.Path.Ref+`"`)
	c.Set(fiber.HeaderContentType, fiber.MIMEOctetStream)
	c.Set(fiber.HeaderAcceptRanges, "bytes")
	c.Set(fiber.HeaderCacheControl, response.CacheByDigest(req.Repo.Public()))
	if c.Method() == fiber.MethodHead {
		return response.Head(c, size)
	}

	offset, length, ranged, ok := mirror.ParseRange(c.Get(fiber.HeaderRange), size)
	if !ok {
		c.Set(fiber.HeaderContentRange, fmt.Sprintf("bytes */%d", size))

		return c.SendStatus(fiber.StatusRequestedRangeNotSatisfiable)
	}

	if ranged {
		body, err := blob.OpenRange(c.Context(), h.Runtime.Blob, hex, offset, length)
		if err != nil {
			return blobLost(c, err)
		}

		c.Status(fiber.StatusPartialContent)
		c.Set(fiber.HeaderContentRange, fmt.Sprintf("bytes %d-%d/%d", offset, offset+length-1, size))

		return c.SendStream(body, int(length))
	}

	s3 := h.Runtime.Config.Storage.S3
	if signer, ok := h.Runtime.Blob.(blob.Presigner); ok && s3.Redirect {
		if target, err := signer.PresignGet(c.Context(), hex, s3.RedirectTTL); err == nil {
			return c.Redirect().Status(fiber.StatusTemporaryRedirect).To(target)
		}
	}

	body, n, err := h.Runtime.Blob.Open(c.Context(), hex)
	if err != nil {
		return blobLost(c, err)
	}

	return c.SendStream(body, int(n))
}

// blobLost answers a blob the repository links whose bytes the store does not have as unknown, any other failure as
// a 500.
func blobLost(c fiber.Ctx, err error) error {
	if errors.Is(err, blob.ErrNotFound) {
		return Fail(c, fiber.StatusNotFound, "BLOB_UNKNOWN", "the blob's bytes are gone from the store")
	}

	return response.Internal(c, err)
}

// deleteBlob unlinks a blob from the repository, its bytes collected once nothing names them.
func (h *Handler) deleteBlob(c fiber.Ctx, req Request) error {
	if _, err := h.deleter(c, req); err != nil {
		return err
	}

	hex, ok := digestHex(req.Path.Ref)
	if !ok {
		return Fail(c, fiber.StatusBadRequest, "DIGEST_INVALID", "a digest is sha256:<hex>")
	}

	gone, err := h.Runtime.Store.OCI.UnlinkBlob(c.Context(), req.Repo.ID, hex)
	if err != nil {
		return response.Internal(c, err)
	}

	if !gone {
		return Fail(c, fiber.StatusNotFound, "BLOB_UNKNOWN", "the repository has no such blob")
	}

	return response.Empty(c, fiber.StatusAccepted)
}

// upload answers the blob upload API: start one (a mount, or the whole blob at once with ?digest=), send a chunk,
// finish it with its digest, ask where it is, or cancel it.
func (h *Handler) upload(c fiber.Ctx, req Request) error {
	if _, err := h.writer(c, req); err != nil {
		return err
	}

	switch c.Method() {
	case fiber.MethodPost:
		if req.Path.Ref != "" {
			break
		}

		return h.startUpload(c, req)
	case fiber.MethodPatch, fiber.MethodPut, fiber.MethodGet, fiber.MethodDelete:
		if req.Path.Ref == "" {
			break
		}

		u, err := h.Runtime.Store.OCI.Upload(c.Context(), req.Repo.ID, req.Path.Ref)
		if err != nil {
			return response.Internal(c, err)
		}

		if u == nil {
			return Fail(c, fiber.StatusNotFound, "BLOB_UPLOAD_UNKNOWN", "no such upload")
		}

		switch c.Method() {
		case fiber.MethodPatch:
			return h.patchUpload(c, req, u)
		case fiber.MethodPut:
			return h.finishUpload(c, req, u)
		case fiber.MethodGet:
			return h.uploadStatus(c, req, u, fiber.StatusNoContent)
		default:
			if err := h.Runtime.Store.OCI.DeleteUpload(c.Context(), u.ID); err != nil {
				return response.Internal(c, err)
			}

			return c.SendStatus(fiber.StatusNoContent)
		}
	}

	return Fail(c, fiber.StatusMethodNotAllowed, "UNSUPPORTED", "the operation is not supported")
}

// startUpload mounts a blob from another repository the caller reads, takes a whole blob sent with its digest, or
// opens an upload for chunks.
func (h *Handler) startUpload(c fiber.Ctx, req Request) error {
	ctx := c.Context()
	if mount, from := c.Query("mount"), c.Query("from"); mount != "" && from != "" && req.Mount != nil {
		if hex, ok := digestHex(mount); ok {
			source, err := req.Mount(from)
			if err != nil {
				return response.Internal(c, err)
			}

			if source != "" {
				size, held, err := h.Runtime.Store.OCI.BlobSize(ctx, source, hex)
				if err != nil {
					return response.Internal(c, err)
				}

				if held {
					return h.linked(c, req, hex, size)
				}
			}
		}
	}

	if d := c.Query("digest"); d != "" {
		hex, ok := digestHex(d)
		if !ok {
			return Fail(c, fiber.StatusBadRequest, "DIGEST_INVALID", "a digest is sha256:<hex>")
		}

		got, size, err := h.put(c, response.Body(c))
		if err != nil {
			return err
		}

		if got != hex {
			return Fail(c, fiber.StatusBadRequest, "DIGEST_INVALID", "the blob is not what its digest says")
		}

		return h.linked(c, req, hex, size)
	}

	now := time.Now().UTC()
	u := &ocimodel.Upload{ID: ids.New(), RepoID: req.Repo.ID, Chunks: []string{}, CreatedAt: now, UpdatedAt: now}
	if err := h.Runtime.Store.OCI.CreateUpload(ctx, u); err != nil {
		return response.Internal(c, err)
	}

	return h.uploadStatus(c, req, u, fiber.StatusAccepted)
}

// patchUpload adds a chunk, at the offset the upload is at when the client names one.
func (h *Handler) patchUpload(c fiber.Ctx, req Request, u *ocimodel.Upload) error {
	if err := h.appendChunk(c, req, u); err != nil {
		return err
	}

	return h.uploadStatus(c, req, u, fiber.StatusAccepted)
}

// appendChunk stores the body as the upload's next chunk, nothing for an empty one, u's size moved past it.
func (h *Handler) appendChunk(c fiber.Ctx, req Request, u *ocimodel.Upload) error {
	if cr := c.Get(fiber.HeaderContentRange); cr != "" {
		var start, end int64
		if _, err := fmt.Sscanf(cr, "%d-%d", &start, &end); err != nil || start != u.Size {
			return h.rangeRefused(c, req, u)
		}
	}

	hash, size, err := h.put(c, response.Body(c))
	if err != nil {
		return err
	}

	if size == 0 {
		return nil
	}

	if u.Size+size > h.Runtime.Config.Limits.UploadBytes() {
		return Fail(c, fiber.StatusRequestEntityTooLarge, "SIZE_INVALID", "the blob is larger than limits.upload")
	}

	ok, err := h.Runtime.Store.OCI.AppendChunk(c.Context(), u.ID, hash, size, u.Size)
	if err != nil {
		return response.Internal(c, err)
	}

	if !ok {
		return h.rangeRefused(c, req, u)
	}

	u.Chunks, u.Size = append(u.Chunks, hash), u.Size+size

	return nil
}

func (h *Handler) rangeRefused(c fiber.Ctx, req Request, u *ocimodel.Upload) error {
	c.Set(fiber.HeaderLocation, prefix(req)+"/blobs/uploads/"+u.ID)
	c.Set(fiber.HeaderRange, uploadRange(u))

	return Fail(c, fiber.StatusRequestedRangeNotSatisfiable, "BLOB_UPLOAD_INVALID", "the chunk is not at the upload's end")
}

// finishUpload takes the last chunk, if any, and makes the blob of the chunks, checked against the digest. One chunk
// whose digest is the blob's, how docker sends a layer, is the blob as it is.
func (h *Handler) finishUpload(c fiber.Ctx, req Request, u *ocimodel.Upload) error {
	ctx := c.Context()
	hex, ok := digestHex(c.Query("digest"))
	if !ok {
		return Fail(c, fiber.StatusBadRequest, "DIGEST_INVALID", "the upload is finished with its digest, sha256:<hex>")
	}

	if err := h.appendChunk(c, req, u); err != nil {
		return err
	}

	got, size := hex, u.Size
	if len(u.Chunks) != 1 || u.Chunks[0] != hex {
		readers := make([]io.Reader, 0, len(u.Chunks))
		for _, chunk := range u.Chunks {
			rc, _, err := h.Runtime.Blob.Open(ctx, chunk)
			if err != nil {
				return response.Internal(c, err)
			}

			defer func() { _ = rc.Close() }()

			readers = append(readers, rc)
		}

		var err error
		if got, size, err = h.Runtime.Blob.Put(ctx, io.MultiReader(readers...)); err != nil {
			return response.Internal(c, err)
		}
	}

	// A wrong digest keeps the upload, the client may finish it again with the right one.
	if got != hex {
		return Fail(c, fiber.StatusBadRequest, "DIGEST_INVALID", "the blob is not what its digest says")
	}

	if err := h.Runtime.Store.OCI.DeleteUpload(ctx, u.ID); err != nil {
		return response.Internal(c, err)
	}

	return h.linked(c, req, hex, size)
}

// linked links a blob to the repository and answers where it is.
func (h *Handler) linked(c fiber.Ctx, req Request, hex string, size int64) error {
	if err := h.Runtime.Store.OCI.LinkBlob(c.Context(), req.Repo.ID, hex, size); err != nil {
		return response.Internal(c, err)
	}

	c.Set(fiber.HeaderLocation, prefix(req)+"/blobs/sha256:"+hex)
	c.Set("Docker-Content-Digest", "sha256:"+hex)

	return response.Empty(c, fiber.StatusCreated)
}

func (h *Handler) uploadStatus(c fiber.Ctx, req Request, u *ocimodel.Upload, status int) error {
	c.Set(fiber.HeaderLocation, prefix(req)+"/blobs/uploads/"+u.ID)
	c.Set(fiber.HeaderRange, uploadRange(u))
	c.Set("Docker-Upload-UUID", u.ID)

	return response.Empty(c, status)
}

// uploadRange is the Range header of an upload, the bytes it has, 0-0 for none as the spec has it.
func uploadRange(u *ocimodel.Upload) string {
	if u.Size == 0 {
		return "0-0"
	}

	return fmt.Sprintf("0-%d", u.Size-1)
}

// put stores a body in the blob store, at most limits.upload, the refusal answered past it.
func (h *Handler) put(c fiber.Ctx, r io.Reader) (string, int64, error) {
	limit := h.Runtime.Config.Limits.UploadBytes()
	hash, size, err := h.Runtime.Blob.Put(c.Context(), io.LimitReader(r, limit+1))
	if err != nil {
		return "", 0, response.Internal(c, err)
	}

	if size > limit {
		return "", 0, Fail(c, fiber.StatusRequestEntityTooLarge, "SIZE_INVALID", "the blob is larger than limits.upload")
	}

	return hash, size, nil
}
