package pypi

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/ids"
	"github.com/yousysadmin/pkgyard/internal/core/limitio"
	"github.com/yousysadmin/pkgyard/internal/core/metrics"
	"github.com/yousysadmin/pkgyard/internal/core/response"
	"github.com/yousysadmin/pkgyard/internal/domain"
	"github.com/yousysadmin/pkgyard/internal/domain/pkg"
	repomodel "github.com/yousysadmin/pkgyard/internal/models/repo"
)

// fieldLimit bounds a form field of an upload beside the file, a description among them, maxFields and maxFieldBytes
// the fields and their bytes together.
const (
	fieldLimit    = 1 << 20
	maxFields     = 100
	maxFieldBytes = 4 << 20
)

// upload takes twine upload, the legacy API: a multipart form whose content part is the file, the rest what twine
// read of it. What is kept is read from the file itself, the form's sha256_digest checked against it.
func (h *Handler) upload(c fiber.Ctx, req Request) error {
	rc, ok, err := req.Access(domain.NeedWrite)
	if err != nil {
		return response.Internal(c, err)
	}

	if !ok || rc == nil {
		c.Set(fiber.HeaderWWWAuthenticate, `Basic realm="pkgyard"`)

		return text(c, fiber.StatusUnauthorized, "a write token is the password, twine upload -u __token__ -p <token>")
	}

	mediaType, params, err := mime.ParseMediaType(c.Get(fiber.HeaderContentType))
	if err != nil || mediaType != "multipart/form-data" || params["boundary"] == "" {
		return text(c, fiber.StatusBadRequest, "an upload is a multipart form, as twine sends it")
	}

	form := map[string]string{}
	fieldBytes := 0
	var sp *pkg.Spooled
	var filename string
	defer func() {
		if sp != nil {
			_ = sp.Close()
		}
	}()

	mr := multipart.NewReader(response.Body(c), params["boundary"])
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}

		if err != nil {
			return text(c, fiber.StatusBadRequest, "the form could not be read: "+err.Error())
		}

		if part.FormName() != "content" {
			v, err := limitio.ReadAll(part, fieldLimit)
			if err != nil {
				return text(c, fiber.StatusBadRequest, "a form field is too large")
			}

			// twine sends a few dozen fields, the form's size is bounded beside the file's.
			fieldBytes += len(v)
			if len(form) >= maxFields || fieldBytes > maxFieldBytes {
				return text(c, fiber.StatusBadRequest, "the form has too many fields, or too much in them")
			}

			form[part.FormName()] = string(v)

			continue
		}

		if sp != nil {
			return text(c, fiber.StatusBadRequest, "an upload carries one file")
		}

		filename = part.FileName()
		sp, err = pkg.Spool(part, h.Runtime.Config.Limits.UploadBytes())
		if errors.Is(err, pkg.ErrTooLarge) {
			return text(c, fiber.StatusRequestEntityTooLarge, "the file is larger than limits.upload")
		}

		if err != nil {
			return response.Internal(c, err)
		}
	}

	if action := form[":action"]; action != "" && action != "file_upload" {
		return text(c, fiber.StatusBadRequest, "the index takes file_upload alone, not "+action)
	}

	if sp == nil {
		return text(c, fiber.StatusBadRequest, "the form carries no file in content")
	}

	if want := strings.ToLower(form["sha256_digest"]); want != "" && want != sp.SHA256 {
		return text(c, fiber.StatusBadRequest, "the file is not what sha256_digest says it is")
	}

	d, err := Read(filename, sp.Section(), sp.Size)
	if err != nil {
		return text(c, fiber.StatusBadRequest, err.Error())
	}

	return h.store(c, req, rc.User.ID, rc.User.Email, filename, d, sp)
}

// store keeps an uploaded file, once: a file name the project holds is never written again.
func (h *Handler) store(c fiber.Ctx, req Request, userID, email, filename string, d *Dist, sp *pkg.Spooled) error {
	ctx := c.Context()
	path := "files/" + d.Name + "/" + filename
	other, err := h.Runtime.Store.Package.AtPath(ctx, req.Repo.ID, Format, path)
	if err != nil {
		return response.Internal(c, err)
	}

	if other != nil {
		return text(c, fiber.StatusConflict, "File already exists: "+filename)
	}

	fields := map[string]any{FieldFilename: filename, FieldProject: d.Project, FieldRequiresPython: d.RequiresPython}
	if d.Metadata != nil {
		sum := sha256.Sum256(d.Metadata)
		fields[FieldMetadata], fields[FieldMetadataSHA256] = string(d.Metadata), hex.EncodeToString(sum[:])
	}

	p := &repomodel.Package{
		ID: ids.New(), RepoID: req.Repo.ID, Format: Format, Name: d.Name, Version: d.Version, Arch: d.Tags,
		Path: path, Summary: d.Summary, Fields: fields, UploadedBy: email,
	}
	if err := pkg.Commit(ctx, h.Runtime, sp, p, userID); err != nil {
		if errors.Is(err, pkg.ErrExists) {
			return text(c, fiber.StatusConflict, fmt.Sprintf("File already exists: %s %s for %s is uploaded",
				d.Project, d.Version, d.Tags))
		}

		return response.Internal(c, err)
	}

	metrics.PackagesUploaded.Add(Format)
	pkg.Publish(h.Runtime, pkg.EventUploaded, req.Repo, p, nil)

	return text(c, fiber.StatusOK, "OK")
}
