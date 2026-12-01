package serviceaccount

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/crypto"
	"github.com/yousysadmin/pkgyard/internal/core/env"
	"github.com/yousysadmin/pkgyard/internal/core/ids"
	"github.com/yousysadmin/pkgyard/internal/core/response"
	"github.com/yousysadmin/pkgyard/internal/core/validation"
	"github.com/yousysadmin/pkgyard/internal/domain"
	"github.com/yousysadmin/pkgyard/internal/domain/project"
	projectmodel "github.com/yousysadmin/pkgyard/internal/models/project"
	samodel "github.com/yousysadmin/pkgyard/internal/models/serviceaccount"
	usermodel "github.com/yousysadmin/pkgyard/internal/models/user"
)

// DefaultTokenDays is how long a token lasts when the request names no expiry.
const DefaultTokenDays = env.DefaultServiceTokenDays

// secretBytes is the randomness of a token secret.
const secretBytes = 32

// Handler serves the service accounts of the project :id names, to its owners and the administrators.
type Handler struct {
	Runtime *env.Runtime
}

// managed resolves the project :id names, by id or name, and refuses a caller who is neither one of its owners nor
// an administrator. A service account manages nothing, whatever its role holds.
func (h *Handler) managed(c fiber.Ctx) (*projectmodel.Project, error) {
	p, err := domain.Load(c, "project", func(ctx context.Context) (*projectmodel.Project, error) {
		return project.Find(ctx, h.Runtime.Store, c.Params("id"))
	})
	if err != nil {
		return nil, err
	}

	rc := domain.GetRequestContext(c)
	if rc.IsService() {
		return nil, response.Forbidden(c, "a service account does not manage service accounts")
	}

	if rc.User.IsAdmin() {
		return p, nil
	}

	m, err := h.Runtime.Store.Project.Member(c.Context(), p.ID, rc.User.ID)
	if err != nil {
		return nil, response.Internal(c, err)
	}

	// A project the caller is not in answers as one that does not exist, as everywhere else: a name is not confirmed.
	if m == nil {
		return nil, response.NotFound(c, "project not found")
	}

	if !m.Owner {
		return nil, response.Forbidden(c, "service accounts are managed by the project's owners and the administrators")
	}

	return p, nil
}

// load is managed plus the service account :sa names, by id or name.
func (h *Handler) load(c fiber.Ctx) (*projectmodel.Project, *samodel.ServiceAccount, error) {
	p, err := h.managed(c)
	if err != nil {
		return nil, nil, err
	}

	sa, err := domain.Load(c, "service account", func(ctx context.Context) (*samodel.ServiceAccount, error) {
		return h.Runtime.Store.ServiceAccount.Find(ctx, p.ID, c.Params("sa"))
	})
	if err != nil {
		return nil, nil, err
	}

	return p, sa, nil
}

// role finds one of the project's roles by id or name, refusing one that is not the project's.
func (h *Handler) role(c fiber.Ctx, projectID, ref string) (*projectmodel.Role, error) {
	r, err := project.FindRole(c.Context(), h.Runtime.Store, projectID, ref)
	if err != nil {
		return nil, response.Internal(c, err)
	}

	if r != nil {
		return r, nil
	}

	return nil, response.BadRequestFields(c, "the project has no role "+ref,
		[]validation.FieldError{{Field: "role", Rule: "role", Message: "not a role of the project"}})
}

// List returns the project's service accounts with their tokens.
func (h *Handler) List(c fiber.Ctx) error {
	p, resp := h.managed(c)
	if resp != nil {
		return resp
	}

	list, err := h.Runtime.Store.ServiceAccount.List(c.Context(), p.ID)
	if err != nil {
		return response.Internal(c, err)
	}

	return response.Success(c, ListResponse{ServiceAccounts: list})
}

// Create adds a service account to the project with one of its roles. Its users row has no password and no email,
// a label in that column keeps it unique and out of every sign-in.
func (h *Handler) Create(c fiber.Ctx) error {
	p, resp := h.managed(c)
	if resp != nil {
		return resp
	}

	in, ok, resp := validation.Bind[accountInput](c)
	if !ok {
		return resp
	}

	r, resp := h.role(c, p.ID, in.Role)
	if resp != nil {
		return resp
	}

	actor, _ := domain.Actor(c)
	id := ids.New()
	sa := &samodel.ServiceAccount{ID: id, ProjectID: p.ID, Name: in.Name, Description: in.Description, RoleID: r.ID,
		CreatedBy: actor}
	u := &usermodel.User{ID: id, Email: samodel.Label(p.ID, in.Name), AccountType: usermodel.AccountService}
	if err := h.Runtime.Store.ServiceAccount.Create(c.Context(), sa, u); err != nil {
		return response.Internal(c, err)
	}

	return h.answer(c, p.ID, id, response.Created)
}

// answer reads the account back with its joins and writes it with answer, response.Created or response.Success.
func (h *Handler) answer(c fiber.Ctx, projectID, id string, answer func(fiber.Ctx, any) error) error {
	sa, err := domain.Load(c, "service account", func(ctx context.Context) (*samodel.ServiceAccount, error) {
		return h.Runtime.Store.ServiceAccount.Find(ctx, projectID, id)
	})
	if err != nil {
		return err
	}

	return answer(c, GetResponse{ServiceAccount: sa})
}

// Update changes the description or the role.
func (h *Handler) Update(c fiber.Ctx) error {
	p, sa, resp := h.load(c)
	if resp != nil {
		return resp
	}

	in, ok, resp := validation.Bind[accountUpdate](c)
	if !ok {
		return resp
	}

	if in.Description != nil {
		sa.Description = strings.TrimSpace(*in.Description)
	}

	if in.Role != nil {
		r, resp := h.role(c, p.ID, strings.TrimSpace(*in.Role))
		if resp != nil {
			return resp
		}

		sa.RoleID = r.ID
	}

	if err := h.Runtime.Store.ServiceAccount.Update(c.Context(), sa); err != nil {
		return response.Internal(c, err)
	}

	return h.answer(c, p.ID, sa.ID, response.Success)
}

// Delete removes the account and with it every token it holds.
func (h *Handler) Delete(c fiber.Ctx) error {
	_, sa, resp := h.load(c)
	if resp != nil {
		return resp
	}

	if err := h.Runtime.Store.ServiceAccount.Delete(c.Context(), sa.ID); err != nil {
		return response.Internal(c, err)
	}

	return response.NoContent(c)
}

// CreateToken makes a token for the account and answers its secret, which is never shown again. Every token
// expires, at most auth.service_token_max_days after it is made.
func (h *Handler) CreateToken(c fiber.Ctx) error {
	_, sa, resp := h.load(c)
	if resp != nil {
		return resp
	}

	in, ok, resp := validation.Bind[tokenInput](c)
	if !ok {
		return resp
	}

	days := cmp.Or(in.ExpiresInDays, DefaultTokenDays)

	if most := h.Runtime.Config.Auth.ServiceTokenDays(); days > most {
		msg := fmt.Sprintf("a token lasts at most %d days, auth.service_token_max_days", most)

		return response.BadRequestFields(c, msg,
			[]validation.FieldError{{Field: "expires_in_days", Rule: "max", Message: msg}})
	}

	raw := crypto.RandomToken(secretBytes)

	secret := samodel.TokenPrefix + raw
	actor, email := domain.Actor(c)
	now := time.Now().UTC()
	t := &samodel.Token{ID: ids.New(), AccountID: sa.ID, Name: in.Name, TokenHash: crypto.HashToken(secret),
		CreatedBy: actor, CreatedAt: now, ExpiresAt: now.AddDate(0, 0, days)}
	if err := h.Runtime.Store.ServiceAccount.PutToken(c.Context(), t); err != nil {
		return response.Internal(c, err)
	}

	t.CreatedBy = email

	return response.Created(c, TokenResponse{Token: t, Secret: secret})
}

// RevokeToken deletes one of the account's tokens, which stops working at once.
func (h *Handler) RevokeToken(c fiber.Ctx) error {
	_, sa, resp := h.load(c)
	if resp != nil {
		return resp
	}

	gone, err := h.Runtime.Store.ServiceAccount.DeleteToken(c.Context(), sa.ID, c.Params("token"))
	if err != nil {
		return response.Internal(c, err)
	}

	if !gone {
		return response.NotFound(c, "token not found")
	}

	return response.NoContent(c)
}
