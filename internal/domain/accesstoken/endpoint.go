package accesstoken

import (
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/crypto"
	"github.com/yousysadmin/pkgyard/internal/core/ids"
	"github.com/yousysadmin/pkgyard/internal/core/response"
	"github.com/yousysadmin/pkgyard/internal/core/validation"
	"github.com/yousysadmin/pkgyard/internal/database"
	"github.com/yousysadmin/pkgyard/internal/domain"
	tokenmodel "github.com/yousysadmin/pkgyard/internal/models/accesstoken"
)

// List answers the project's tokens.
func (h *Handler) List(c fiber.Ctx) error {
	tokens, err := h.Runtime.Store.AccessToken.List(c.Context(), domain.GetRequestContext(c).ProjectID())
	if err != nil {
		return response.Internal(c, err)
	}

	return response.Success(c, ListResponse{Tokens: tokens})
}

// Create makes a token in the request's project, answering its secret this once.
func (h *Handler) Create(c fiber.Ctx) error {
	rc := domain.GetRequestContext(c)
	if rc.ProjectID() == "" {
		return response.BadRequest(c, "a token is made in a project, choose one first")
	}

	in, ok, resp := validation.Bind[createInput](c)
	if !ok {
		return resp
	}

	// A token can be no wider than whoever mints it, the rule roles follow too.
	level := tokenmodel.Permission(in.Permission)
	if !rc.Permissions.Covers(Permissions(level).List()) {
		return response.Forbidden(c, "a token cannot hold what you do not hold yourself")
	}

	t := &tokenmodel.Token{ID: ids.New(), ProjectID: rc.ProjectID(), Name: in.Name, Permission: level}
	if in.Repo != "" {
		r, err := h.Runtime.Store.Repo.Find(c.Context(), rc.ProjectID(), in.Repo)
		if err != nil {
			return response.Internal(c, err)
		}

		if r == nil {
			return response.BadRequest(c, "repo names no repository of the project")
		}

		t.RepoID, t.Repo = r.ID, r.Name
	}

	if in.ExpiresInDays > 0 {
		at := time.Now().UTC().AddDate(0, 0, in.ExpiresInDays)
		t.ExpiresAt = &at
	}

	secret := tokenmodel.TokenPrefix + crypto.RandomToken(secretBytes)
	if err := h.Runtime.Store.AccessToken.Create(c.Context(), t, crypto.HashToken(secret), rc.User.ID); err != nil {
		if database.UniqueViolation(err, "") {
			return response.Conflict(c, "the project already has a token named "+in.Name)
		}

		return response.Internal(c, err)
	}

	t.CreatedBy = rc.User.Email

	return response.Created(c, CreateResponse{Token: t, Secret: secret})
}

// Delete revokes a token, by id or name, which stops working at once.
func (h *Handler) Delete(c fiber.Ctx) error {
	rc := domain.GetRequestContext(c)
	if rc.ProjectID() == "" {
		return response.BadRequest(c, "a token is revoked in its project, choose one first")
	}

	gone, err := h.Runtime.Store.AccessToken.Delete(c.Context(), rc.ProjectID(), c.Params("token"))
	if err != nil {
		return response.Internal(c, err)
	}

	if !gone {
		return response.NotFound(c, "token not found")
	}

	return response.NoContent(c)
}
