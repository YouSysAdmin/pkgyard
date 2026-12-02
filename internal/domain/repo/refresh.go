package repo

import (
	"cmp"
	"slices"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/response"
	"github.com/yousysadmin/pkgyard/internal/core/validation"
	"github.com/yousysadmin/pkgyard/internal/domain/mirror"
	mirrormodel "github.com/yousysadmin/pkgyard/internal/models/mirror"
	repomodel "github.com/yousysadmin/pkgyard/internal/models/repo"
)

// refreshInput is what a mirror of an OS repository keeps fresh: its targets in the format's words, and how many
// minutes apart, a minute at least, every_hours for a client that says it in hours.
type refreshInput struct {
	Targets      []string `json:"targets"       validate:"required,min=1,max=64"`
	EveryMinutes int      `json:"every_minutes" validate:"min=0,max=43200"`
	EveryHours   int      `json:"every_hours"   validate:"min=0,max=720"`
}

// RefreshResponse is what a mirror keeps fresh, nil for nothing, and its format, which says what a target is.
type RefreshResponse struct {
	Refresh *mirrormodel.Refresh `json:"refresh"`
	Format  string               `json:"format"`
}

// GetRefresh answers what a mirror of an OS repository keeps fresh.
func (h *Handler) GetRefresh(c fiber.Ctx) error {
	r, up, err := h.osMirror(c)
	if err != nil {
		return err
	}

	f, err := h.Runtime.Store.Mirror.Refresh(c.Context(), r.ID)
	if err != nil {
		return response.Internal(c, err)
	}

	return response.Success(c, RefreshResponse{Refresh: f, Format: up.Format})
}

// SetRefresh sets what a mirror keeps fresh, run at once.
func (h *Handler) SetRefresh(c fiber.Ctx) error {
	r, up, err := h.osMirror(c)
	if err != nil {
		return err
	}

	in, ok, resp := validation.Bind[refreshInput](c)
	if !ok {
		return resp
	}

	f := &mirrormodel.Refresh{RepoID: r.ID, EverySecs: cmp.Or(in.EveryMinutes*60, in.EveryHours*3600, 6*3600),
		Targets: []string{}}

	for _, t := range in.Targets {
		t = strings.Trim(strings.TrimSpace(t), "/")
		if t == "" || slices.Contains(f.Targets, t) {
			continue
		}

		if err := mirror.CheckTarget(up.Format, t); err != nil {
			return response.BadRequest(c, err.Error())
		}

		f.Targets = append(f.Targets, t)
	}

	if len(f.Targets) == 0 {
		return response.BadRequest(c, "name a target to keep fresh")
	}

	old, err := h.Runtime.Store.Mirror.Refresh(c.Context(), r.ID)
	if err != nil {
		return response.Internal(c, err)
	}

	if err := h.Runtime.Store.Mirror.SetRefresh(c.Context(), f); err != nil {
		return response.Internal(c, err)
	}

	// Other targets release what the old ones pinned, the run that follows pins what the new ones read.
	if old != nil && !slices.Equal(old.Targets, f.Targets) {
		if err := h.Runtime.Store.Mirror.Unpin(c.Context(), r.ID, up.Format, []string{""}); err != nil {
			return response.Internal(c, err)
		}
	}

	h.Runtime.WakeRefresher()

	return h.GetRefresh(c)
}

// DeleteRefresh stops keeping a mirror fresh, what it pinned released to eviction.
func (h *Handler) DeleteRefresh(c fiber.Ctx) error {
	r, up, err := h.osMirror(c)
	if err != nil {
		return err
	}

	gone, err := h.Runtime.Store.Mirror.DeleteRefresh(c.Context(), r.ID)
	if err != nil {
		return response.Internal(c, err)
	}

	if !gone {
		return response.NotFound(c, "the mirror keeps nothing fresh")
	}

	if err := h.Runtime.Store.Mirror.Unpin(c.Context(), r.ID, up.Format, []string{""}); err != nil {
		return response.Internal(c, err)
	}

	return response.NoContent(c)
}

// RunRefresh makes a mirror's refresh due now.
func (h *Handler) RunRefresh(c fiber.Ctx) error {
	r, _, err := h.osMirror(c)
	if err != nil {
		return err
	}

	ok, err := h.Runtime.Store.Mirror.RunRefreshNow(c.Context(), r.ID)
	if err != nil {
		return response.Internal(c, err)
	}

	if !ok {
		return response.NotFound(c, "the mirror keeps nothing fresh")
	}

	h.Runtime.WakeRefresher()

	return response.NoContent(c)
}

// osMirror reads the repository :repo names and the OS repository it mirrors, refusing one that mirrors none.
func (h *Handler) osMirror(c fiber.Ctx) (*repomodel.Repo, *mirrormodel.Upstream, error) {
	r, err := Load(c, h.Runtime.Store, c.Params("repo"))
	if err != nil {
		return nil, nil, err
	}

	if r.Type != repomodel.System {
		return nil, nil, response.BadRequest(c, "indexes are kept fresh for a mirror of an OS repository")
	}

	up, err := h.osUpstream(c, r)
	if err != nil {
		return nil, nil, err
	}

	if up == nil {
		return nil, nil, response.BadRequest(c, "the repository mirrors nothing, it has no indexes to keep fresh")
	}

	return r, up, nil
}
