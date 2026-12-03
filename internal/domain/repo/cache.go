package repo

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/paging"
	"github.com/yousysadmin/pkgyard/internal/core/response"
	"github.com/yousysadmin/pkgyard/internal/domain/mirror"
	mirrormodel "github.com/yousysadmin/pkgyard/internal/models/mirror"
	repomodel "github.com/yousysadmin/pkgyard/internal/models/repo"
	"github.com/yousysadmin/pkgyard/internal/pkgformat/formats"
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

// Cache pages what a mirror keeps, packages by name and the newest version first, then the rest by path, ?q= in the
// path, ?kind= packages or indexes, ?limit= and ?offset=.
func (h *Handler) Cache(c fiber.Ctx) error {
	r, format, err := h.mirrorFormat(c)
	if err != nil {
		return err
	}

	kind := c.Query("kind")
	if kind != "" && kind != mirror.KindPackages && kind != mirror.KindIndexes {
		return response.BadRequest(c, "kind must be packages or indexes")
	}

	keys, err := h.Runtime.Store.Mirror.CacheKeys(c.Context(), r.ID, format, c.Query("q"), kind)
	if err != nil {
		return response.Internal(c, err)
	}

	paths := cacheOrder(format, keys)
	pg := paging.Within(c, 500)
	page := paths[min(pg.Offset, len(paths)):min(pg.Offset+pg.Limit, len(paths))]
	entries, err := h.Runtime.Store.Mirror.CacheEntries(c.Context(), r.ID, format, page)
	if err != nil {
		return response.Internal(c, err)
	}

	at := make(map[string]int, len(page))
	for i, p := range page {
		at[p] = i
	}

	slices.SortFunc(entries, func(a, b *mirrormodel.Entry) int { return cmp.Compare(at[a.Path], at[b.Path]) })

	var byHash []string
	for _, e := range entries {
		if format == "apt" && mirror.IndexPath(format, e.Path) {
			byHash = append(byHash, e.Path)
		}
	}

	names := mirror.ByHashNames(c.Context(), h.Runtime, r.ID, byHash)
	out := CacheResponse{Files: make([]CachedFile, 0, len(entries)), Total: len(paths)}
	for _, e := range entries {
		f := CachedFile{Path: e.Path, Index: names[e.Path], Size: e.Size, Kind: mirror.KindOf(format, e.Path,
			e.Immutable), Immutable: e.Immutable, Pinned: e.Pinned, FetchedAt: e.FetchedAt, LastUsedAt: e.LastAccessAt}
		if f.Kind == mirror.KindPackage {
			f.Name, f.Version, _ = mirror.PackageOf(format, e.Path)
		}

		out.Files = append(out.Files, f)
	}

	return response.Success(c, out)
}

// cacheOrder sorts the cached paths: packages first, by name and the newest version first, then the rest by path.
func cacheOrder(format string, keys []*mirrormodel.Entry) []string {
	compare := strings.Compare
	if f, ok := formats.Get(format); ok {
		compare = f.CompareVersions
	}

	type key struct {
		path, name, version string
		pkg                 bool
	}

	list := make([]key, 0, len(keys))
	for _, e := range keys {
		k := key{path: e.Path}
		if mirror.KindOf(format, e.Path, e.Immutable) == mirror.KindPackage {
			k.name, k.version, k.pkg = mirror.PackageOf(format, e.Path)
		}

		list = append(list, k)
	}

	slices.SortFunc(list, func(a, b key) int {
		if a.pkg != b.pkg {
			if a.pkg {
				return -1
			}

			return 1
		}

		return cmp.Or(strings.Compare(a.name, b.name), compare(b.version, a.version), strings.Compare(a.path,
			b.path))
	})

	out := make([]string, len(list))
	for i, k := range list {
		out[i] = k.path
	}

	return out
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

// UpstreamPackage is a package an OS mirror's upstream offers, read out of the indexes the mirror keeps, and
// whether the mirror keeps the package itself.
type UpstreamPackage struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Arch    string `json:"arch"`
	Target  string `json:"target"`
	Path    string `json:"path"`
	Size    int64  `json:"size"`
	Cached  bool   `json:"cached"`
}

// UpstreamResponse is a page of what an OS mirror's upstream offers and how many there are.
type UpstreamResponse struct {
	Packages []UpstreamPackage `json:"packages"`
	Total    int               `json:"total"`
}

// UpstreamPackages pages what an OS mirror's upstream offers by the indexes the mirror keeps, by name and the newest
// version first, ?q= in the name, ?cached=true or false, ?limit= and ?offset=.
func (h *Handler) UpstreamPackages(c fiber.Ctx) error {
	r, format, err := h.mirrorFormat(c)
	if err != nil {
		return err
	}

	if r.Type != repomodel.System {
		return response.BadRequest(c, "the upstream's packages are listed for an OS mirror")
	}

	cached := c.Query("cached")
	if cached != "" && cached != "true" && cached != "false" {
		return response.BadRequest(c, "cached must be true or false")
	}

	compare := strings.Compare
	if f, ok := formats.Get(format); ok {
		compare = f.CompareVersions
	}

	// Sorted once for every caller, shared and read only: filtered into a list of its own.
	list, err := mirror.Listing(c.Context(), h.Runtime, r.ID, format, func(a, b mirror.Listed) int {
		return cmp.Or(strings.Compare(a.Name, b.Name), compare(b.Version, a.Version), strings.Compare(a.Target,
			b.Target), strings.Compare(a.Arch, b.Arch))
	})
	if err != nil {
		return response.Internal(c, err)
	}

	if q := strings.ToLower(strings.TrimSpace(c.Query("q"))); q != "" {
		var matched []mirror.Listed
		for _, l := range list {
			if strings.Contains(strings.ToLower(l.Name), q) {
				matched = append(matched, l)
			}
		}

		list = matched
	}

	var kept map[string]bool
	if cached != "" {
		if kept, err = h.cachedOf(c, r.ID, format, list); err != nil {
			return response.Internal(c, err)
		}

		want := cached == "true"
		var matched []mirror.Listed
		for _, l := range list {
			if kept[l.Path] == want {
				matched = append(matched, l)
			}
		}

		list = matched
	}

	pg := paging.Within(c, 500)
	limit, offset := pg.Limit, pg.Offset
	page := list[min(offset, len(list)):min(offset+limit, len(list))]
	if kept == nil {
		if kept, err = h.cachedOf(c, r.ID, format, page); err != nil {
			return response.Internal(c, err)
		}
	}

	out := UpstreamResponse{Packages: make([]UpstreamPackage, 0, len(page)), Total: len(list)}
	for _, l := range page {
		out.Packages = append(out.Packages, UpstreamPackage{Name: l.Name, Version: l.Version, Arch: l.Arch,
			Target: l.Target, Path: l.Path, Size: l.Size, Cached: kept[l.Path]})
	}

	return response.Success(c, out)
}

// cachedOf answers which of the packages listed the mirror keeps.
func (h *Handler) cachedOf(c fiber.Ctx, repoID, format string, list []mirror.Listed) (map[string]bool, error) {
	paths := make([]string, len(list))
	for i, l := range list {
		paths[i] = l.Path
	}

	return h.Runtime.Store.Mirror.CachedPaths(c.Context(), repoID, format, paths)
}
