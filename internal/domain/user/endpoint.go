package user

import (
	"cmp"
	"context"
	"errors"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/env"
	"github.com/yousysadmin/pkgyard/internal/core/ids"
	"github.com/yousysadmin/pkgyard/internal/core/response"
	"github.com/yousysadmin/pkgyard/internal/core/validation"
	"github.com/yousysadmin/pkgyard/internal/domain"
	"github.com/yousysadmin/pkgyard/internal/domain/auth"
	usermodel "github.com/yousysadmin/pkgyard/internal/models/user"
)

// Handler serves the account routes, all admin only.
type Handler struct {
	Runtime *env.Runtime
}

// createInput takes the role, member when it is left out.
type createInput struct {
	Email    string `json:"email"    validate:"required,email,max=254" normalize:"normalize"`
	Password string `json:"password" validate:"required,min=12,max=256"`
	Role     string `json:"role"     validate:"omitempty,oneof=admin member"`
}

type updateInput struct {
	Email    *string `json:"email"    validate:"omitempty,email,max=254" normalize:"normalize"`
	Password *string `json:"password" validate:"omitempty,min=12,max=256"`
	Role     *string `json:"role"     validate:"omitempty,oneof=admin member"`
	Disabled *bool   `json:"disabled"`

	// ResetSecondFactor removes the account's authenticator, passkeys and recovery codes,
	// for a person who lost all of them.
	ResetSecondFactor bool `json:"reset_second_factor"`
}

// ListResponse is every account.
type ListResponse struct {
	Users []*usermodel.User `json:"users"`
}

// GetResponse is one account.
type GetResponse struct {
	User *usermodel.User `json:"user"`
}

// List returns every account.
func (h *Handler) List(c fiber.Ctx) error {
	users, err := h.Runtime.Store.User.List(c.Context())
	if err != nil {
		return response.Internal(c, err)
	}

	return response.Success(c, ListResponse{Users: users})
}

// Create adds an account.
func (h *Handler) Create(c fiber.Ctx) error {
	in, ok, resp := validation.Bind[createInput](c)
	if !ok {
		return resp
	}

	if err := auth.CheckPassword(in.Password); err != nil {
		return response.BadRequest(c, err.Error())
	}

	hash, err := auth.HashPassword(in.Password)
	if err != nil {
		return response.Internal(c, err)
	}

	u := &usermodel.User{ID: ids.New(), Email: in.Email, PasswordHash: hash, Role: cmp.Or(in.Role, usermodel.RoleMember)}
	if err := h.Runtime.Store.User.Put(c.Context(), u); err != nil {
		return response.Internal(c, err)
	}

	return response.Created(c, GetResponse{User: u})
}

// Update changes an account. An admin cannot demote or disable themselves, which keeps
// at least one administrator reachable.
func (h *Handler) Update(c fiber.Ctx) error {
	id := c.Params("id")
	get := func(ctx context.Context) (*usermodel.User, error) { return h.Runtime.Store.User.GetByID(ctx, id) }
	u, err := domain.LoadWhere(c, "user not found", get, person)
	if err != nil {
		return err
	}

	in, ok, resp := validation.Bind[updateInput](c)
	if !ok {
		return resp
	}

	demote := in.Role != nil && *in.Role != usermodel.RoleAdmin
	self := isSelf(c, u)
	if self && (demote || (in.Disabled != nil && *in.Disabled)) {
		return response.Conflict(c, "you cannot demote or disable your own account")
	}

	if self && in.ResetSecondFactor {
		return response.Conflict(c, "remove your own second factor on your account page")
	}

	// The account page asks for the current password first, an administrator's session alone must not replace it.
	if self && in.Password != nil {
		return response.Conflict(c, "change your own password on your account page")
	}

	if in.Password != nil && !u.ManagesOwnCredentials() {
		return response.BadRequest(c, "the password of a single sign-on account is kept by the provider")
	}

	if in.Email != nil {
		u.Email = *in.Email
	}

	if in.Password != nil {
		if err := auth.CheckPassword(*in.Password); err != nil {
			return response.BadRequest(c, err.Error())
		}

		hash, err := auth.HashPassword(*in.Password)
		if err != nil {
			return response.Internal(c, err)
		}

		u.PasswordHash = hash
	}

	if in.Role != nil {
		u.Role = *in.Role
	}

	if in.Disabled != nil {
		u.Disabled = *in.Disabled
	}

	// The row was read a moment ago: written back whole it would undo a password its owner changed meanwhile, so
	// each part goes through its own write.
	if in.Email != nil || in.Disabled != nil {
		u.Normalize()
		if err := h.Runtime.Store.User.SetProfile(c.Context(), u.ID, u.Email, u.Disabled); err != nil {
			return response.Internal(c, err)
		}
	}

	if in.Password != nil {
		if err := h.Runtime.Store.User.SetPassword(c.Context(), u.ID, u.PasswordHash); err != nil {
			return response.Internal(c, err)
		}
	}

	if in.Role != nil {
		if err := h.Runtime.Store.User.SetRole(c.Context(), u.ID, u.Role); err != nil {
			return response.Internal(c, err)
		}
	}

	if in.ResetSecondFactor {
		if err := h.Runtime.Store.User.ResetSecondFactor(c.Context(), u.ID); err != nil {
			return response.Internal(c, err)
		}

		by, _ := domain.Actor(c)
		h.Runtime.Log.Warn("second factor reset by an administrator", "user", u.ID, "by", by)

		if u, err = domain.LoadWhere(c, "user not found", get, person); err != nil {
			return err
		}
	}

	if (in.Disabled != nil && *in.Disabled) || in.Password != nil || in.ResetSecondFactor {
		if _, err := h.Runtime.Store.Session.RevokeAll(c.Context(), u.ID); err != nil {
			return response.Internal(c, err)
		}
	}

	return response.Success(c, GetResponse{User: u})
}

// Delete removes an account, never the caller's own.
func (h *Handler) Delete(c fiber.Ctx) error {
	u, err := domain.LoadWhere(c, "user not found", func(ctx context.Context) (*usermodel.User, error) {
		return h.Runtime.Store.User.GetByID(ctx, c.Params("id"))
	}, person)
	if err != nil {
		return err
	}

	// Compared on the row: the path may spell the same id in another case.
	if isSelf(c, u) {
		return response.Conflict(c, "you cannot delete your own account")
	}

	if err := h.Runtime.Store.User.Delete(c.Context(), u.ID); err != nil {
		if errors.Is(err, ErrSoleOwner) {
			return response.Conflict(c, err.Error())
		}

		return response.Internal(c, err)
	}

	return response.NoContent(c)
}

// isSelf reports whether the account is the caller's own.
func isSelf(c fiber.Ctx, u *usermodel.User) bool {
	id, _ := domain.Actor(c)

	return id == u.ID
}

// person keeps the account routes to people: a service account is changed through its project.
func person(u *usermodel.User) bool { return !u.IsService() }
