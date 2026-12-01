package audit

import (
	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/env"
	"github.com/yousysadmin/pkgyard/internal/core/ids"
	"github.com/yousysadmin/pkgyard/internal/core/paging"
	"github.com/yousysadmin/pkgyard/internal/core/response"
	"github.com/yousysadmin/pkgyard/internal/domain/project"
	"github.com/yousysadmin/pkgyard/internal/domain/store"
	auditmodel "github.com/yousysadmin/pkgyard/internal/models/audit"
)

// Handler serves the trail, admin only.
type Handler struct {
	Runtime *env.Runtime
}

// ListResponse is a page of entries.
type ListResponse struct {
	Entries []*auditmodel.Entry `json:"entries"`
	Total   int                 `json:"total"`
}

// List pages the trail, filtered by ?user_id=, ?action= (a word of the summary), ?target=, ?outcome= or ?project=
// (the project the request was made in, by id or name).
func (h *Handler) List(c fiber.Ctx) error {
	pg := paging.From(c)
	f := store.AuditFilter{
		UserID: c.Query("user_id"), Action: c.Query("action"), Target: c.Query("target"), Outcome: c.Query("outcome"),
	}
	if ref := c.Query("project"); ref != "" {
		p, err := project.Find(c.Context(), h.Runtime.Store, ref)
		if err != nil {
			return response.Internal(c, err)
		}

		// The trail outlives a deleted project, which its id still names.
		switch {
		case p != nil:
			f.ProjectID = p.ID
		case ids.Valid(ref):
			f.ProjectID = ref
		default:
			return response.NotFound(c, "project not found")
		}
	}

	entries, total, err := h.Runtime.Store.Audit.List(c.Context(), f, pg.Limit, pg.Offset)
	if err != nil {
		return response.Internal(c, err)
	}

	return response.Success(c, ListResponse{Entries: entries, Total: total})
}

// Record stores an entry of the trail. A failure is logged and goes no further: the request it describes has
// been answered already.
func Record(c fiber.Ctx, rt *env.Runtime, e *auditmodel.Entry) {
	if err := rt.Store.Audit.Put(c.Context(), e); err != nil {
		rt.Log.Warn("audit entry not recorded", "action", e.Action, "err", err)
	}
}
