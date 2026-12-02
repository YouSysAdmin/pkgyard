package signingkey

import (
	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/pgp"
	"github.com/yousysadmin/pkgyard/internal/core/response"
	"github.com/yousysadmin/pkgyard/internal/core/validation"
	"github.com/yousysadmin/pkgyard/internal/database"
	"github.com/yousysadmin/pkgyard/internal/domain"
	keymodel "github.com/yousysadmin/pkgyard/internal/models/signingkey"
)

// load resolves the key :key names, by id or name in the request's project, by id for an administrator over every
// project.
func (h *Handler) load(c fiber.Ctx) (*keymodel.Key, error) {
	return domain.LoadRef(c, "signing key", c.Params("key"), h.Runtime.Store.SigningKey.Find,
		h.Runtime.Store.SigningKey.Get)
}

// List answers the project's keys.
func (h *Handler) List(c fiber.Ctx) error {
	keys, err := h.Runtime.Store.SigningKey.List(c.Context(), domain.GetRequestContext(c).ProjectID())
	if err != nil {
		return response.Internal(c, err)
	}

	return response.Success(c, ListResponse{Keys: keys})
}

// Get answers one key with its public half.
func (h *Handler) Get(c fiber.Ctx) error {
	k, err := h.load(c)
	if err != nil {
		return err
	}

	return response.Success(c, GetResponse{Key: k})
}

// Create makes a key in the project, or imports the armored private key the request carries. An imported key must
// be unprotected: the server signs with it unattended.
func (h *Handler) Create(c fiber.Ctx) error {
	rc, err := domain.InProject(c, "a key is made in a project")
	if err != nil {
		return err
	}

	in, ok, resp := validation.Bind[createInput](c)
	if !ok {
		return resp
	}

	var key *pgp.Key
	switch {
	case in.PrivateKey != "" && in.Algorithm != "":
		return response.BadRequest(c, "an imported key has its own algorithm, leave algorithm out")
	case in.PrivateKey != "":
		key, err = pgp.Parse(in.PrivateKey)
		if err != nil {
			return response.BadRequest(c, err.Error())
		}
	case in.Algorithm != "":
		key, err = pgp.Generate("pkgyard "+rc.Project.Name, "", in.Algorithm)
	default:
		key, err = Generate(h.Runtime, rc.Project.Name)
	}

	if err != nil {
		return response.Internal(c, err)
	}

	k, err := Save(c.Context(), h.Runtime, rc.ProjectID(), in.Name, rc.User.ID, key)
	if database.UniqueViolation(err, "") {
		return response.Conflict(c, "the project already has a key named "+in.Name)
	}

	if err != nil {
		return response.Internal(c, err)
	}

	return response.Created(c, GetResponse{Key: k})
}

// Delete removes a key no repository signs with.
func (h *Handler) Delete(c fiber.Ctx) error {
	k, err := h.load(c)
	if err != nil {
		return err
	}

	if k.Repos > 0 {
		return response.Conflict(c, "repositories sign with this key, give them another first")
	}

	if err := h.Runtime.Store.SigningKey.Delete(c.Context(), k.ID); err != nil {
		if database.InUse(err) {
			return response.Conflict(c, "repositories sign with this key, give them another first")
		}

		return response.Internal(c, err)
	}

	return response.NoContent(c)
}
