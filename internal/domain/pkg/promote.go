package pkg

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/ids"
	"github.com/yousysadmin/pkgyard/internal/core/response"
	"github.com/yousysadmin/pkgyard/internal/core/validation"
	"github.com/yousysadmin/pkgyard/internal/database"
	"github.com/yousysadmin/pkgyard/internal/domain"
	"github.com/yousysadmin/pkgyard/internal/domain/repo"
	"github.com/yousysadmin/pkgyard/internal/domain/store"
	"github.com/yousysadmin/pkgyard/internal/models/permission"
	repomodel "github.com/yousysadmin/pkgyard/internal/models/repo"
	"github.com/yousysadmin/pkgyard/internal/pkgformat"
	"github.com/yousysadmin/pkgyard/internal/pkgformat/formats"
)

// promoteInput copies packages of a format from one dist to another: every package, or those named, name or
// name@version. Replace makes the target hold those alone, what it had besides removed, how a dist is rolled back.
type promoteInput struct {
	Format   string   `json:"format"   validate:"required"`
	From     string   `json:"from"     validate:"required,max=64"`
	To       string   `json:"to"       validate:"required,max=64"`
	Packages []string `json:"packages" validate:"max=1000"`
	Replace  bool     `json:"replace"`
}

// snapshotInput freezes a dist of a format as a new dist named Name.
type snapshotInput struct {
	Format string `json:"format" validate:"required"`
	Dist   string `json:"dist"   validate:"required,max=64"`
	Name   string `json:"name"   validate:"required,max=64"`
}

// PromoteResponse is what a promote did: packages copied, already there, and removed from the target by a replace.
type PromoteResponse struct {
	Copied  int `json:"copied"`
	Skipped int `json:"skipped"`
	Removed int `json:"removed"`
}

// SnapshotsResponse are a repository's snapshots.
type SnapshotsResponse struct {
	Snapshots []store.Snapshot `json:"snapshots"`
}

// SnapshotResponse is one snapshot, just made.
type SnapshotResponse struct {
	Snapshot *store.Snapshot `json:"snapshot"`
}

// errFrozen is a write to a snapshot.
var errFrozen = errors.New("is a snapshot, frozen: delete the snapshot or promote into another dist")

// systemFormat is the repository's format to promote or snapshot in: a system repository's, of one with dists.
func systemFormat(r *repomodel.Repo, name string) (pkgformat.Format, error) {
	if r.Type != repomodel.System {
		return nil, errors.New("promotes and snapshots are a system repository's")
	}

	f, ok := formats.Get(name)
	if !ok {
		return nil, fmt.Errorf("format must be one of %s", strings.Join(formats.Names(), ", "))
	}

	if _, err := f.Target("", ""); err == nil {
		return nil, fmt.Errorf("%s has no dists to promote between or snapshot", name)
	}

	return f, nil
}

// Promote copies packages from one dist to another and asks for the target's index.
func (h *Handler) Promote(c fiber.Ctx) error {
	r, err := repo.Load(c, h.Runtime.Store, c.Params("repo"))
	if err != nil {
		return err
	}

	in, ok, resp := validation.Bind[promoteInput](c)
	if !ok {
		return resp
	}

	f, err := systemFormat(r, in.Format)
	if err != nil {
		return response.BadRequest(c, err.Error())
	}

	in.From, in.To = strings.TrimSpace(in.From), strings.TrimSpace(in.To)
	if in.From == in.To {
		return response.BadRequest(c, "from and to are the same dist")
	}

	// Replace removes what the target held besides, so it takes the right to delete packages.
	if in.Replace && !domain.GetRequestContext(c).Can(permission.ResourcePackages, permission.ActionDelete) {
		return response.Forbidden(c, "replace removes packages, which takes packages:delete")
	}

	out, err := h.promote(c, r, f, in.From, in.To, in.Packages, in.Replace)
	if err != nil {
		return err
	}

	return response.Success(c, out)
}

// promote copies the selected packages of from into to, skipping those it holds, removing the rest of it on replace.
// Each copy shares the file, its path the format's in the target. The answer is written on a refusal.
func (h *Handler) promote(c fiber.Ctx, r *repomodel.Repo, f pkgformat.Format, from, to string, names []string,
	replace bool,
) (*PromoteResponse, error) {
	// The frozen check, the copies and the publish name the dist as stored, never another spelling of it.
	if !pkgformat.ValidWord(to) {
		return nil, response.BadRequest(c, fmt.Sprintf("dist %q is not a word of letters, digits and . _ + -", to))
	}

	ctx := c.Context()
	st := h.Runtime.Store.Package
	if frozen, err := st.Snapshot(ctx, r.ID, f.Name(), to); err != nil || frozen != nil {
		if err != nil {
			return nil, response.Internal(c, err)
		}

		return nil, response.Conflict(c, to+" "+errFrozen.Error())
	}

	source, err := st.InDist(ctx, r.ID, f.Name(), from)
	if err != nil {
		return nil, response.Internal(c, err)
	}

	selected := selectPackages(source, names)
	if len(selected) == 0 {
		return nil, response.BadRequest(c, fmt.Sprintf("%s holds nothing of what was named", from))
	}

	target, err := st.InDist(ctx, r.ID, f.Name(), to)
	if err != nil {
		return nil, response.Internal(c, err)
	}

	key := func(p *repomodel.Package) string {
		return p.Component + "\x00" + p.Name + "\x00" + p.Version + "\x00" + p.Arch
	}
	held := map[string]bool{}
	for _, p := range target {
		held[key(p)] = true
	}

	// Every copy is checked before the first is stored, a refusal leaves the target as it was.
	rc := domain.GetRequestContext(c)
	out := &PromoteResponse{}
	wanted := map[string]bool{}
	var copies []*repomodel.Package
	for _, s := range selected {
		wanted[key(s)] = true
		if held[key(s)] {
			out.Skipped++

			continue
		}

		tg, err := f.Target(to, s.Component)
		if err != nil {
			return nil, response.BadRequest(c, err.Error())
		}

		p := *s
		p.ID, p.Dist, p.Component, p.CreatedAt = ids.New(), tg.Dist, tg.Component, time.Time{}
		p.Path = f.Path(tg, &pkgformat.Meta{Name: s.Name, Version: s.Version, Arch: s.Arch, Summary: s.Summary,
			Fields: s.Fields})
		p.UploadedBy = rc.User.Email
		if other, err := st.AtPath(ctx, r.ID, f.Name(), p.Path); err != nil {
			return nil, response.Internal(c, err)
		} else if other != nil && other.BlobHash != p.BlobHash {
			return nil, response.ConflictCode(c, ConflictPathTaken, p.Path+" holds another file in "+to)
		}

		copies = append(copies, &p)
	}

	for _, p := range copies {
		// One copied at the same moment by another request is held already.
		if err := st.Create(ctx, p, rc.User.ID); err != nil {
			if !database.UniqueViolation(err, "") {
				return nil, response.Internal(c, err)
			}

			out.Skipped++

			continue
		}

		out.Copied++
	}

	if replace {
		for _, p := range target {
			if !wanted[key(p)] {
				if err := st.Delete(ctx, p.ID); err != nil {
					return nil, response.Internal(c, err)
				}

				out.Removed++
			}
		}
	}

	if err := h.Runtime.Store.Publish.Request(ctx, r.ID, f.Name(), to, time.Now().UTC()); err != nil {
		return nil, response.Internal(c, err)
	}

	h.Runtime.WakePublisher()

	return out, nil
}

// selectPackages are the packages named, name for every version of it, name@version for one, all for none.
func selectPackages(source []*repomodel.Package, names []string) []*repomodel.Package {
	if len(names) == 0 {
		return source
	}

	var out []*repomodel.Package
	for _, p := range source {
		for _, n := range names {
			name, version, pinned := strings.Cut(strings.TrimSpace(n), "@")
			if p.Name == name && (!pinned || p.Version == version) {
				out = append(out, p)

				break
			}
		}
	}

	return out
}

// Snapshots answers a repository's snapshots.
func (h *Handler) Snapshots(c fiber.Ctx) error {
	r, err := repo.Load(c, h.Runtime.Store, c.Params("repo"))
	if err != nil {
		return err
	}

	list, err := h.Runtime.Store.Package.Snapshots(c.Context(), r.ID)
	if err != nil {
		return response.Internal(c, err)
	}

	return response.Success(c, SnapshotsResponse{Snapshots: list})
}

// CreateSnapshot freezes a dist as a new dist: its packages copied, the files shared, its index built.
func (h *Handler) CreateSnapshot(c fiber.Ctx) error {
	r, err := repo.Load(c, h.Runtime.Store, c.Params("repo"))
	if err != nil {
		return err
	}

	in, ok, resp := validation.Bind[snapshotInput](c)
	if !ok {
		return resp
	}

	f, err := systemFormat(r, in.Format)
	if err != nil {
		return response.BadRequest(c, err.Error())
	}

	if !pkgformat.ValidWord(in.Name) || in.Name == in.Dist {
		return response.BadRequest(c, "a snapshot's name is a new dist, a word of letters, digits and . _ + -")
	}

	existing, err := h.Runtime.Store.Package.InDist(c.Context(), r.ID, f.Name(), in.Name)
	if err != nil {
		return response.Internal(c, err)
	}

	if len(existing) > 0 {
		return response.Conflict(c, in.Name+" holds packages already, a snapshot is a new dist")
	}

	if frozen, err := h.frozen(c.Context(), r.ID, f.Name(), in.Name); err != nil || frozen {
		if err != nil {
			return response.Internal(c, err)
		}

		return response.Conflict(c, in.Name+" is a snapshot already")
	}

	// The copies go in first, the dist is frozen after: promote refuses a frozen target.
	out, err := h.promote(c, r, f, in.Dist, in.Name, nil, false)
	if err != nil {
		return err
	}

	rc := domain.GetRequestContext(c)
	sn := &store.Snapshot{Format: f.Name(), Dist: in.Name, Source: in.Dist, CreatedBy: rc.User.Email}
	if err := h.Runtime.Store.Package.CreateSnapshot(c.Context(), r.ID, sn); err != nil {
		return response.Internal(c, err)
	}

	sn.Packages = out.Copied

	return response.Created(c, SnapshotResponse{Snapshot: sn})
}

// DeleteSnapshot removes a snapshot with its packages, and its index.
func (h *Handler) DeleteSnapshot(c fiber.Ctx) error {
	r, err := repo.Load(c, h.Runtime.Store, c.Params("repo"))
	if err != nil {
		return err
	}

	format, dist := c.Params("format"), c.Params("dist")
	sn, err := h.Runtime.Store.Package.Snapshot(c.Context(), r.ID, format, dist)
	if err != nil {
		return response.Internal(c, err)
	}

	if sn == nil {
		return response.NotFound(c, "snapshot not found")
	}

	if err := h.Runtime.Store.Package.DeleteSnapshot(c.Context(), r.ID, format, dist); err != nil {
		return response.Internal(c, err)
	}

	if err := h.Runtime.Store.Publish.Request(c.Context(), r.ID, format, dist, time.Now().UTC()); err != nil {
		return response.Internal(c, err)
	}

	h.Runtime.WakePublisher()

	return response.NoContent(c)
}

// frozen reports whether a format's dist is a snapshot, nothing written to it.
func (h *Handler) frozen(ctx context.Context, repoID, format, dist string) (bool, error) {
	sn, err := h.Runtime.Store.Package.Snapshot(ctx, repoID, format, dist)

	return sn != nil, err
}
