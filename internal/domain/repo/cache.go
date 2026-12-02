package repo

import (
	"strconv"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/response"
	"github.com/yousysadmin/pkgyard/internal/domain/mirror"
	repomodel "github.com/yousysadmin/pkgyard/internal/models/repo"
)

// CachedFile is a file a mirror keeps: its path at the upstream, the name and version of a package read from its file
// name, the name of an index kept by its digest, its size, its kind (package or index), whether it is kept for good
// (a package or a file named by its digest) or asked for again, whether a refresh or a sync rule pinned it, when it
// was fetched and last asked for.
type CachedFile struct {
	Path       string    `json:"path"`
	Name       string    `json:"name,omitempty"`
	Version    string    `json:"version,omitempty"`
	Index      string    `json:"index,omitempty"`
	Size       int64     `json:"size"`
	Kind       string    `json:"kind"`
	Immutable  bool      `json:"immutable"`
	Pinned     bool      `json:"pinned"`
	FetchedAt  time.Time `json:"fetched_at"`
	LastUsedAt time.Time `json:"last_used_at"`
}

// CacheResponse is a page of a mirror's cached files and how many there are.
type CacheResponse struct {
	Files []CachedFile `json:"files"`
	Total int          `json:"total"`
}

// Cache pages what a mirror keeps, ?q= in the path, ?kind= packages or indexes, ?limit= and ?offset=.
func (h *Handler) Cache(c fiber.Ctx) error {
	r, format, err := h.mirrorFormat(c)
	if err != nil {
		return err
	}

	kind := c.Query("kind")
	if kind != "" && kind != mirror.KindPackages && kind != mirror.KindIndexes {
		return response.BadRequest(c, "kind must be packages or indexes")
	}

	limit, _ := strconv.Atoi(c.Query("limit", "50"))
	offset, _ := strconv.Atoi(c.Query("offset", "0"))
	limit, offset = min(max(limit, 1), 500), max(offset, 0)
	entries, total, err := h.Runtime.Store.Mirror.CachePage(c.Context(), r.ID, format, c.Query("q"), kind, limit,
		offset)
	if err != nil {
		return response.Internal(c, err)
	}

	var byHash []string
	for _, e := range entries {
		if format == "apt" && mirror.IndexPath(format, e.Path) {
			byHash = append(byHash, e.Path)
		}
	}

	names := mirror.ByHashNames(c.Context(), h.Runtime, r.ID, byHash)
	out := CacheResponse{Files: make([]CachedFile, 0, len(entries)), Total: total}
	for _, e := range entries {
		f := CachedFile{Path: e.Path, Index: names[e.Path], Size: e.Size, Kind: mirror.KindOf(format, e.Path,
			e.Immutable), Immutable: e.Immutable, Pinned: e.Pinned, FetchedAt: e.FetchedAt, LastUsedAt: e.LastAccessAt}
		if f.Kind == "package" {
			f.Name, f.Version, _ = mirror.PackageOf(format, e.Path)
		}

		out.Files = append(out.Files, f)
	}

	return response.Success(c, out)
}

// DropCachedFile drops one file a mirror keeps, ?path=, fetched again when next asked for.
func (h *Handler) DropCachedFile(c fiber.Ctx) error {
	r, format, err := h.mirrorFormat(c)
	if err != nil {
		return err
	}

	n, err := h.Runtime.Store.Mirror.DropEntries(c.Context(), r.ID, format, []string{c.Query("path")}, nil)
	if err != nil {
		return response.Internal(c, err)
	}

	if n == 0 {
		return response.NotFound(c, "the mirror keeps no such file")
	}

	return response.NoContent(c)
}

// mirrorFormat reads the repository :repo names and the format it mirrors: its type, or a system repository's
// upstream's, refusing one that mirrors nothing.
func (h *Handler) mirrorFormat(c fiber.Ctx) (*repomodel.Repo, string, error) {
	r, err := Load(c, h.Runtime.Store, c.Params("repo"))
	if err != nil {
		return nil, "", err
	}

	if r.Type != repomodel.System {
		return r, string(r.Type), nil
	}

	up, err := h.osUpstream(c, r)
	if err != nil {
		return nil, "", err
	}

	if up == nil {
		return nil, "", response.BadRequest(c, "the repository mirrors nothing, it has no cache")
	}

	return r, up.Format, nil
}
