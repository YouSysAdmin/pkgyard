package repo

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/ids"
	"github.com/yousysadmin/pkgyard/internal/core/pgp"
	"github.com/yousysadmin/pkgyard/internal/core/response"
	"github.com/yousysadmin/pkgyard/internal/core/validation"
	"github.com/yousysadmin/pkgyard/internal/database"
	"github.com/yousysadmin/pkgyard/internal/domain"
	"github.com/yousysadmin/pkgyard/internal/domain/mirror"
	"github.com/yousysadmin/pkgyard/internal/domain/signingkey"
	"github.com/yousysadmin/pkgyard/internal/domain/store"
	mirrormodel "github.com/yousysadmin/pkgyard/internal/models/mirror"
	"github.com/yousysadmin/pkgyard/internal/models/permission"
	repomodel "github.com/yousysadmin/pkgyard/internal/models/repo"
	keymodel "github.com/yousysadmin/pkgyard/internal/models/signingkey"
	"github.com/yousysadmin/pkgyard/internal/pkgformat"
	"github.com/yousysadmin/pkgyard/internal/pkgformat/formats"
)

// Load resolves the repository ref names, by id or name in the request's project. An administrator looking at every
// project names one by id. Another project's answers as missing.
// A token limited to one repository finds no other.
func Load(c fiber.Ctx, st *store.Store, ref string) (*repomodel.Repo, error) {
	rc := domain.GetRequestContext(c)
	project, only := rc.ProjectID(), rc.Repo()

	return domain.LoadWhere(c, "repository not found", func(ctx context.Context) (*repomodel.Repo, error) {
		if project != "" {
			return st.Repo.Find(ctx, project, ref)
		}

		if !ids.Valid(ref) {
			return nil, nil
		}

		return st.Repo.Get(ctx, ref)
	}, func(r *repomodel.Repo) bool { return only == "" || r.ID == only })
}

// List answers the request's project's repositories, every project's to an administrator with none chosen.
func (h *Handler) List(c fiber.Ctx) error {
	rc := domain.GetRequestContext(c)
	repos, err := h.Runtime.Store.Repo.List(c.Context(), rc.ProjectID())
	if err != nil {
		return response.Internal(c, err)
	}

	if only := rc.Repo(); only != "" {
		repos = slices.DeleteFunc(repos, func(r *repomodel.Repo) bool { return r.ID != only })
	}

	return response.Success(c, ListResponse{Repos: repos, Formats: formats.Names()})
}

// Get answers one repository with where clients reach it and the places it holds packages in.
func (h *Handler) Get(c fiber.Ctx) error {
	r, err := Load(c, h.Runtime.Store, c.Params("repo"))
	if err != nil {
		return err
	}

	return h.answer(c, r)
}

// answer writes a repository with where clients reach it and the places it holds packages in.
func (h *Handler) answer(c fiber.Ctx, r *repomodel.Repo) error {
	return h.answerWith(c, r, response.Success)
}

// answerWith is answer through write, response.Created for a new repository.
func (h *Handler) answerWith(c fiber.Ctx, r *repomodel.Repo, write func(fiber.Ctx, any) error) error {
	if err := h.Runtime.Store.Repo.Stats(c.Context(), r); err != nil {
		return response.Internal(c, err)
	}

	dists, err := h.Runtime.Store.Package.Dists(c.Context(), r.ID)
	if err != nil {
		return response.Internal(c, err)
	}

	pending, err := h.Runtime.Store.Publish.Pending(c.Context(), r.ID)
	if err != nil {
		return response.Internal(c, err)
	}

	answer := GetResponse{Repo: r, URL: Address(c, h.Runtime.Config, r), Arches: Arches(r), Dists: dists, Pending: pending}
	// A registry's upstream is of its type, a system repository's of the one format it mirrors, if any.
	format := string(r.Type)
	if r.Type == repomodel.System {
		if answer.Upstream, err = h.osUpstream(c, r); err != nil {
			return err
		}

		if answer.Upstream != nil {
			format = answer.Upstream.Format
			answer.Upstream.KeyFingerprints = mirror.KeyFingerprints(answer.Upstream)
		}
	} else if answer.Upstream, err = h.Runtime.Store.Mirror.Upstream(c.Context(), r.ID, format); err != nil {
		return response.Internal(c, err)
	}

	// Who the upstream signs in as, and through which proxy, is for those who may change it.
	if up := answer.Upstream; up != nil && !domain.GetRequestContext(c).Permissions.Has(permission.ResourceRepos, permission.ActionWrite) {
		shown := *up
		shown.Username, shown.Proxy = "", ""
		answer.Upstream = &shown
	}

	if r.Type != repomodel.System || answer.Upstream != nil {
		stats, err := h.Runtime.Store.Mirror.Stats(c.Context(), r.ID)
		if err != nil {
			return response.Internal(c, err)
		}

		answer.Cache = &mirrormodel.Stats{Format: format}
		for _, st := range stats {
			if st.Format == format {
				answer.Cache = &st
			}
		}
	}

	return write(c, answer)
}

// Create makes a repository in the request's project. It is private unless asked otherwise.
func (h *Handler) Create(c fiber.Ctx) error {
	rc := domain.GetRequestContext(c)
	if rc.ProjectID() == "" {
		return response.BadRequest(c, "a repository is made in a project, choose one first")
	}

	in, ok, resp := validation.Bind[createInput](c)
	if !ok {
		return resp
	}

	r := &repomodel.Repo{
		ID:           ids.New(),
		ProjectID:    rc.ProjectID(),
		Project:      rc.Project.Name,
		Name:         in.Name,
		Type:         repomodel.System,
		Visibility:   repomodel.Private,
		Description:  in.Description,
		KeepVersions: in.KeepVersions,
		Browse:       in.Browse,
	}
	if in.Visibility != "" {
		r.Visibility = repomodel.Visibility(in.Visibility)
	}

	// A taken name is refused before anything is made for the repository, a default key among it. The unique key
	// still holds a name taken in between.
	if taken, err := h.Runtime.Store.Repo.Find(c.Context(), r.ProjectID, r.Name); err != nil {
		return response.Internal(c, err)
	} else if taken != nil {
		return response.Conflict(c, "the project already has a repository named "+r.Name)
	}

	if in.Type != "" {
		r.Type = repomodel.Type(in.Type)
	}

	if r.Type != repomodel.System {
		return h.createRegistry(c, rc, r, in)
	}

	if in.Upstream != "" || in.UpstreamFormat != "" {
		return h.createOSMirror(c, rc, r, in)
	}

	if len(in.UpstreamPrivate) > 0 || in.Proxy != "" {
		return response.BadRequest(c, "private names and a proxy are an upstream's, the repository has none")
	}

	// A package of a format that is signed, rpm or pacman, is signed on upload unless asked otherwise.
	r.SignPackages = repomodel.SignAll
	if in.SignPackages != "" {
		r.SignPackages = repomodel.SignPackages(in.SignPackages)
	}

	arches, err := checkArches(in.Architectures)
	if err != nil {
		return response.BadRequest(c, err.Error())
	}

	r.Architectures = arches

	key, err := h.key(c, in.SigningKey)
	if err != nil {
		return err
	}

	r.SigningKeyID, r.SigningKey, r.SigningKeyFingerprint = key.ID, key.Name, key.Fingerprint

	if err := h.Runtime.Store.Repo.Create(c.Context(), r, rc.User.ID); err != nil {
		if database.UniqueViolation(err, "") {
			return response.Conflict(c, "the project already has a repository named "+r.Name)
		}

		return response.Internal(c, err)
	}

	h.publish(EventCreated, r)

	return h.answerWith(c, r, response.Created)
}

// createOSMirror makes a system repository mirroring one format of an OS distribution's repository: no key, its
// indexes served as the upstream signed them, nothing uploaded to it.
func (h *Handler) createOSMirror(c fiber.Ctx, rc *domain.RequestContext, r *repomodel.Repo, in createInput) error {
	if in.Upstream == "" || in.UpstreamFormat == "" {
		return response.BadRequest(c, "a mirror of an OS repository names its upstream and its format, apt, rpm, "+
			"arch or apk")
	}

	if field := systemOnly(len(in.Architectures) > 0, in.Browse, in.KeepVersions > 0,
		in.SigningKey != "" && !in.Resign, in.SignPackages != ""); field != "" {
		return response.BadRequest(c, field+" is a repository's that holds what is uploaded, not a mirror's")
	}

	if len(in.UpstreamPrivate) > 0 {
		return response.BadRequest(c, "a mirror of an OS repository takes no private names")
	}

	plan, err := h.planUpstream(c, r, upstreamChange{URL: &in.Upstream, Proxy: given(&in.Proxy),
		Format: in.UpstreamFormat, Username: given(&in.UpstreamUsername), Password: given(&in.UpstreamPassword),
		Key: given(&in.UpstreamKey), KeyURL: given(&in.UpstreamKeyURL), Resign: &in.Resign})
	if err != nil {
		return err
	}

	if err := h.resignKey(c, r, plan, in.SigningKey); err != nil {
		return err
	}

	r.SignPackages, r.Architectures = repomodel.SignOff, []string{}
	if err := h.createWith(c, rc, r, plan); err != nil {
		return err
	}

	h.publish(EventCreated, r)

	return h.answerWith(c, r, response.Created)
}

// osUpstream is the upstream a system repository mirrors, nil for one that holds what is uploaded.
func (h *Handler) osUpstream(c fiber.Ctx, r *repomodel.Repo) (*mirrormodel.Upstream, error) {
	ups, err := h.Runtime.Store.Mirror.Upstreams(c.Context(), r.ID)
	if err != nil {
		return nil, response.Internal(c, err)
	}

	if len(ups) == 0 {
		return nil, nil
	}

	return ups[0], nil
}

// createRegistry makes an npm, gem or pypi repository: no key, no architectures, its upstream set at once. A gem one with an
// upstream mirrors it, without one it is a private source.
func (h *Handler) createRegistry(c fiber.Ctx, rc *domain.RequestContext, r *repomodel.Repo, in createInput) error {
	if field := systemOnly(len(in.Architectures) > 0, in.Browse, in.KeepVersions > 0 && r.Type != repomodel.OCI,
		in.SigningKey != "", in.SignPackages != ""); field != "" {
		return response.BadRequest(c, field+" is a system or OCI repository's")
	}

	if in.ProtectedTags != nil {
		tags, err := checkProtected(r.Type, in.ProtectedTags)
		if err != nil {
			return response.BadRequest(c, err.Error())
		}

		r.ProtectedTags = tags
	}

	var private *[]string
	if len(in.UpstreamPrivate) > 0 {
		private = &in.UpstreamPrivate
	}

	plan, err := h.planUpstream(c, r, upstreamChange{URL: given(&in.Upstream), Private: private,
		Proxy: given(&in.Proxy), Username: given(&in.UpstreamUsername), Password: given(&in.UpstreamPassword)})
	if err != nil {
		return err
	}

	r.SignPackages, r.Architectures = repomodel.SignOff, []string{}
	if err := h.createWith(c, rc, r, plan); err != nil {
		return err
	}

	h.publish(EventCreated, r)

	return h.answerWith(c, r, response.Created)
}

// createWith stores a new repository and its upstream, the repository removed again when the upstream fails.
func (h *Handler) createWith(c fiber.Ctx, rc *domain.RequestContext, r *repomodel.Repo, plan *upstreamPlan) error {
	if err := h.Runtime.Store.Repo.Create(c.Context(), r, rc.User.ID); err != nil {
		if database.UniqueViolation(err, "") {
			return response.Conflict(c, "the project already has a repository named "+r.Name)
		}

		return response.Internal(c, err)
	}

	if err := h.applyUpstream(c, r, plan); err != nil {
		_ = h.Runtime.Store.Repo.Delete(c.Context(), r.ID)

		return err
	}

	return nil
}

// given is a setting a create named, nil for one left empty.
func given(s *string) *string {
	if *s == "" {
		return nil
	}

	return s
}

// systemOnly names the first setting given that only a system repository has, empty for none.
func systemOnly(arches, browse, keep, key, sign bool) string {
	names := []string{"architectures", "browse", "keep_versions", "signing_key", "sign_packages"}
	for i, given := range []bool{arches, browse, keep, key, sign} {
		if given {
			return names[i]
		}
	}

	return ""
}

// Update renames a repository or changes its visibility, description or retention. Its format stays.
func (h *Handler) Update(c fiber.Ctx) error {
	r, err := Load(c, h.Runtime.Store, c.Params("repo"))
	if err != nil {
		return err
	}

	in, ok, resp := validation.Bind[updateInput](c)
	if !ok {
		return resp
	}

	// A system repository holds what is uploaded or mirrors an OS repository, it is made one or the other.
	var osUp *mirrormodel.Upstream
	if r.Type == repomodel.System {
		if osUp, err = h.osUpstream(c, r); err != nil {
			return err
		}
	}

	if osUp != nil {
		resign := osUp.Resign
		if in.Resign != nil {
			resign = *in.Resign
		}

		if field := systemOnly(in.Architectures != nil, in.Browse != nil, in.KeepVersions != nil,
			in.SigningKey != nil && !resign, in.SignPackages != nil); field != "" {
			return response.BadRequest(c, field+" is a repository's that holds what is uploaded, not a mirror's")
		}
	}

	if r.Type == repomodel.System && (in.Upstream != nil || in.Proxy != nil) {
		if osUp == nil {
			return response.BadRequest(c, "the repository holds what is uploaded, a mirror of an OS repository is "+
				"a repository of its own")
		}

		if in.Upstream != nil && *in.Upstream == "" {
			return response.BadRequest(c, "a mirror of an OS repository keeps its upstream, delete the repository "+
				"to stop mirroring")
		}
	}

	if r.Type == repomodel.System && in.UpstreamPrivate != nil {
		return response.BadRequest(c, "private names are an npm or pypi repository's")
	}

	if r.Type != repomodel.System {
		if field := systemOnly(in.Architectures != nil, in.Browse != nil,
			in.KeepVersions != nil && r.Type != repomodel.OCI, in.SigningKey != nil, in.SignPackages != nil); field != "" {
			return response.BadRequest(c, field+" is a system or OCI repository's")
		}

		// A gem source or an OCI repository is a mirror or holds what is pushed, that would be hidden behind an
		// upstream. A mirror's count is what it cached, its upstream changed freely.
		if (r.Type == repomodel.Gem || r.Type == repomodel.OCI) && in.Upstream != nil && *in.Upstream != "" {
			if err := h.Runtime.Store.Repo.Stats(c.Context(), r); err != nil {
				return response.Internal(c, err)
			}

			up, err := h.Runtime.Store.Mirror.Upstream(c.Context(), r.ID, string(r.Type))
			if err != nil {
				return response.Internal(c, err)
			}

			if up == nil && r.PackageCount > 0 {
				return response.BadRequest(c,
					"the repository holds what was pushed to it, a mirror is a repository of its own")
			}
		}
	}

	if in.Name != nil {
		r.Name = *in.Name
	}

	if in.Visibility != nil {
		r.Visibility = repomodel.Visibility(*in.Visibility)
	}

	if in.Description != nil {
		r.Description = *in.Description
	}

	if in.KeepVersions != nil {
		r.KeepVersions = *in.KeepVersions
	}

	if in.ProtectedTags != nil {
		tags, err := checkProtected(r.Type, *in.ProtectedTags)
		if err != nil {
			return response.BadRequest(c, err.Error())
		}

		r.ProtectedTags = tags
	}

	if in.Browse != nil {
		r.Browse = *in.Browse
	}

	rebuild := false
	if in.Architectures != nil {
		arches, err := checkArches(*in.Architectures)
		if err != nil {
			return response.BadRequest(c, err.Error())
		}

		rebuild = !slices.Equal(arches, r.Architectures)
		r.Architectures = arches
	}

	if in.SignPackages != nil {
		r.SignPackages = repomodel.SignPackages(*in.SignPackages)
	}

	rekey, keyBefore := false, r.SigningKeyID
	if in.SigningKey != nil {
		if osUp != nil {
			if err := needKeys(c); err != nil {
				return err
			}
		}

		key, err := h.keyIn(c, r.ProjectID, *in.SigningKey)
		if err != nil {
			return err
		}

		if err := h.Runtime.Store.Repo.Stats(c.Context(), r); err != nil {
			return response.Internal(c, err)
		}

		// apk signs its index with the key's RSA half, a repository holding apk packages keeps an RSA key.
		if !IsRSA(key) && slices.Contains(r.Formats, "apk") {
			return response.BadRequest(c, fmt.Sprintf("the repository holds apk packages, signed with an RSA key, %s is %s",
				key.Name, key.Algorithm))
		}

		rekey = key.ID != r.SigningKeyID
		r.SigningKeyID, r.SigningKey, r.SigningKeyFingerprint = key.ID, key.Name, key.Fingerprint
	}

	plan, err := h.planUpstream(c, r, upstreamChange{URL: in.Upstream, Private: in.UpstreamPrivate, Proxy: in.Proxy,
		Username: in.UpstreamUsername, Password: in.UpstreamPassword, Key: in.UpstreamKey, KeyURL: in.UpstreamKeyURL,
		Resign: in.Resign})
	if err != nil {
		return err
	}

	if err := h.resignKey(c, r, plan, ""); err != nil {
		return err
	}

	ch := store.RepoChange{Name: in.Name, Visibility: in.Visibility, Description: in.Description,
		KeepVersions: in.KeepVersions, Browse: in.Browse, SignPackages: in.SignPackages}
	if in.ProtectedTags != nil {
		ch.ProtectedTags = &r.ProtectedTags
	}

	if in.Architectures != nil {
		ch.Architectures = &r.Architectures
	}

	// Asked for, or made for a mirror that now signs its indexes again.
	if in.SigningKey != nil || r.SigningKeyID != keyBefore {
		ch.SigningKeyID = &r.SigningKeyID
	}

	if err := h.Runtime.Store.Repo.Update(c.Context(), r.ID, ch); err != nil {
		if database.UniqueViolation(err, "") {
			return response.Conflict(c, "the project already has a repository named "+r.Name)
		}

		return response.Internal(c, err)
	}

	if err := h.applyUpstream(c, r, plan); err != nil {
		return err
	}

	// Every index is signed again with the new key, or built for the new architectures.
	if rekey || rebuild {
		if err := h.Runtime.Store.Publish.RequestAll(c.Context(), r.ID, time.Now().UTC()); err != nil {
			return response.Internal(c, err)
		}

		h.Runtime.WakePublisher()
	}

	h.publish(EventChanged, r)

	// Read again, the answer has what another request changed meanwhile too.
	if r, err = h.Runtime.Store.Repo.Get(c.Context(), r.ID); err != nil {
		return response.Internal(c, err)
	} else if r == nil {
		return response.NotFound(c, "repository not found")
	}

	return h.answer(c, r)
}

// Publish asks for every index of the repository to be built again.
func (h *Handler) Publish(c fiber.Ctx) error {
	r, err := Load(c, h.Runtime.Store, c.Params("repo"))
	if err != nil {
		return err
	}

	if err := h.Runtime.Store.Publish.RequestAll(c.Context(), r.ID, time.Now().UTC()); err != nil {
		return response.Internal(c, err)
	}

	h.Runtime.WakePublisher()

	return h.answer(c, r)
}

// key is the key a new repository signs with: the one ref names in the request's project, or the project's
// default, made now when it has none.
func (h *Handler) key(c fiber.Ctx, ref string) (*keymodel.Key, error) {
	rc := domain.GetRequestContext(c)
	if ref != "" {
		return h.keyIn(c, rc.ProjectID(), ref)
	}

	k, err := signingkey.Default(c.Context(), h.Runtime, rc.ProjectID(), rc.Project.Name, rc.User.ID)
	if err != nil {
		return nil, response.Internal(c, err)
	}

	return k, nil
}

// keyIn is the key ref names in the project, a 400 when there is none.
func (h *Handler) keyIn(c fiber.Ctx, projectID, ref string) (*keymodel.Key, error) {
	k, err := h.Runtime.Store.SigningKey.Find(c.Context(), projectID, ref)
	if err != nil {
		return nil, response.Internal(c, err)
	}

	if k == nil {
		return nil, response.BadRequest(c, "signing_key names no key of the project")
	}

	return k, nil
}

// NeedsRSA reports whether a format signs its index with the key's RSA half: apk does.
func NeedsRSA(f pkgformat.Format) bool {
	_, rsa := f.(pkgformat.RSAIndexer)

	return rsa
}

// IsRSA reports whether a key has an RSA half to sign with.
func IsRSA(k *keymodel.Key) bool { return strings.HasPrefix(k.Algorithm, "rsa") }

// ClearCache drops everything a mirror has cached, every file asked for again of its upstream. The blobs nothing
// names any more are collected later.
func (h *Handler) ClearCache(c fiber.Ctx) error {
	r, format, err := h.mirrorFormat(c)
	if err != nil {
		return err
	}

	n, err := h.Runtime.Store.Mirror.DropEntries(c.Context(), r.ID, format, nil, []string{""})
	if err != nil {
		return response.Internal(c, err)
	}

	return response.Success(c, ClearCacheResponse{Dropped: n})
}

// Delete removes a repository with every package in it.
func (h *Handler) Delete(c fiber.Ctx) error {
	r, err := Load(c, h.Runtime.Store, c.Params("repo"))
	if err != nil {
		return err
	}

	if err := h.Runtime.Store.Repo.Delete(c.Context(), r.ID); err != nil {
		return response.Internal(c, err)
	}

	h.publish(EventDeleted, r)

	return response.NoContent(c)
}

// checkArches cleans a repository's architectures: trimmed, lowercase, once each, sorted, each one of
// pkgformat.CommonArches.
func checkArches(in []string) ([]string, error) {
	out := []string{}
	for _, a := range in {
		a = strings.ToLower(strings.TrimSpace(a))
		if a == "" {
			continue
		}

		if !slices.Contains(pkgformat.CommonArches, a) {
			return nil, fmt.Errorf("%q is not an architecture, name one of %s", a, strings.Join(pkgformat.CommonArches, ", "))
		}

		out = append(out, a)
	}

	slices.Sort(out)

	return slices.Compact(out), nil
}

// Arches are the architectures a repository's dists are indexed for, in the common words: its own, the defaults when
// it names none. Those of the packages it holds come on top.
func Arches(r *repomodel.Repo) []string {
	if len(r.Architectures) > 0 {
		return r.Architectures
	}

	return pkgformat.DefaultArches
}

// FormatArches are Arches in a format's words, an architecture the format lacks left out.
func FormatArches(r *repomodel.Repo, f pkgformat.Format) []string {
	var out []string
	for _, a := range Arches(r) {
		if w := f.ArchFor(a); w != "" {
			out = append(out, w)
		}
	}

	return out
}

// upstreamChange is what a request sets of a repository's upstream, nil for what it leaves.
type upstreamChange struct {
	URL, Proxy, Username, Password *string
	Private                        *[]string

	// Key and KeyURL set the keys an OS mirror's upstream signs with, Resign turns signing its indexes again on.
	Key, KeyURL *string
	Resign      *bool

	// Format is a system repository's upstream's, apt, rpm, arch or apk, the one it has when empty.
	Format string
}

// hostName is a DNS name in ASCII: labels of letters, digits, hyphens and underscores, dot separated.
var hostName = regexp.MustCompile(`^[A-Za-z0-9_]([A-Za-z0-9_-]{0,61}[A-Za-z0-9_])?(\.[A-Za-z0-9_]([A-Za-z0-9_-]{0,61}[A-Za-z0-9_])?)*\.?$`)

// validHost takes a DNS name or an IP address, nothing a shell, sed or URL reads as syntax.
func validHost(h string) bool {
	if _, err := netip.ParseAddr(h); err == nil {
		return true
	}

	return len(h) <= 253 && hostName.MatchString(h)
}

// osUpstreamPath is the path an OS mirror's upstream may have, nothing a shell or sed reads as syntax.
var osUpstreamPath = regexp.MustCompile(`^[A-Za-z0-9._~/-]*$`)

// dockerHubNames are the names Docker Hub goes by, its registry API being at registry-1.docker.io alone.
var dockerHubNames = map[string]bool{"docker.io": true, "index.docker.io": true, "hub.docker.com": true,
	"registry.hub.docker.com": true, "registry-1.docker.io": true}

// upstreamPlan is what a change writes of a repository's upstream: the one to store, or the format whose upstream
// goes.
type upstreamPlan struct {
	set  *mirrormodel.Upstream
	drop string
}

// planUpstream checks a change of a repository's upstream and builds what it writes, nothing written yet, so a
// refusal comes before the repository is stored: a URL sets it, "" removes it with its cache, the private names, the
// proxy and, for an OCI repository, the user and password set those of the upstream set or kept, the password sealed.
// A nil plan changes nothing.
func (h *Handler) planUpstream(c fiber.Ctx, r *repomodel.Repo, ch upstreamChange) (*upstreamPlan, error) {
	raw, private, proxy := ch.URL, ch.Private, ch.Proxy
	if raw == nil && private == nil && proxy == nil && ch.Username == nil && ch.Password == nil && ch.Key == nil &&
		ch.KeyURL == nil && ch.Resign == nil {
		return nil, nil
	}

	if r.Type != repomodel.System && (ch.Key != nil || ch.KeyURL != nil || ch.Resign != nil) {
		return nil, response.BadRequest(c, "the upstream's key and signing its indexes again are an OS mirror's")
	}

	format := string(r.Type)
	if r.Type == repomodel.System {
		format = ch.Format
		if format == "" {
			up, err := h.osUpstream(c, r)
			if err != nil {
				return nil, err
			}

			if up == nil {
				return nil, response.BadRequest(c, "the repository mirrors nothing")
			}

			format = up.Format
		}
	}

	if raw != nil && *raw == "" {
		return &upstreamPlan{drop: format}, nil
	}

	up, err := h.Runtime.Store.Mirror.Upstream(c.Context(), r.ID, format)
	if err != nil {
		return nil, response.Internal(c, err)
	}

	if raw != nil {
		// An address is never echoed as given, it may carry a password.
		u, err := url.Parse(strings.TrimSpace(*raw))
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return nil, response.BadRequest(c, "the upstream must be an http or https address")
		}

		// Credentials in the address, as a Gemfile source carries them, are the upstream's user and password, kept
		// sealed and never in the address served or stored.
		if u.User != nil {
			if ch.Username != nil || ch.Password != nil {
				return nil, response.BadRequest(c, "the upstream's credentials go in the address or in its user and "+
					"password, not both")
			}

			user := u.User.Username()
			pass, _ := u.User.Password()
			ch.Username, ch.Password, u.User = &user, &pass, nil
		}

		if !validHost(u.Hostname()) {
			return nil, response.BadRequest(c, fmt.Sprintf("the upstream's host must be a DNS name or an IP address, "+
				"%q is not", u.Hostname()))
		}

		if up == nil {
			up = &mirrormodel.Upstream{RepoID: r.ID, Format: format}
		}

		// An OS mirror's upstream goes into the shell steps machines run, so it is an address and a plain path.
		if r.Type == repomodel.System && (u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" ||
			!osUpstreamPath.MatchString(u.EscapedPath())) {
			return nil, response.BadRequest(c, fmt.Sprintf("an OS mirror's upstream is an address and a plain path, "+
				"with no query, %q is not", u.Redacted()))
		}

		// A registry is its root, Docker Hub's API at the one host that serves it.
		if r.Type == repomodel.OCI {
			u.Path, u.RawQuery = "", ""
			if dockerHubNames[u.Host] {
				u.Scheme, u.Host = "https", "registry-1.docker.io"
			}
		}

		// Credentials kept are the old upstream's: another origin, a plain http one on the same host included, gets
		// them only when they are given again.
		if old, err := url.Parse(up.URL); up.URL != "" && (err != nil || !mirror.SameOrigin(old, u)) && ch.Password == nil {
			up.Username, up.Password = "", ""
		}

		up.URL = strings.TrimRight(u.String(), "/")
	}

	if up == nil {
		return nil, response.BadRequest(c, "the repository has no upstream to keep names from or reach through a proxy")
	}

	if proxy != nil {
		if up.Proxy, err = h.Runtime.Config.Outbound.PickProxy(*proxy); err != nil {
			return nil, response.BadRequest(c, err.Error())
		}
	}

	if private != nil {
		if r.Type == repomodel.Gem && len(*private) > 0 {
			return nil, response.BadRequest(c, "private names are an npm or pypi repository's")
		}

		if up.Private, err = checkPrivate(r.Type, *private); err != nil {
			return nil, response.BadRequest(c, err.Error())
		}
	}

	if ch.Username != nil {
		up.Username = strings.TrimSpace(*ch.Username)
	}

	if ch.Password != nil {
		up.Password = ""
		if *ch.Password != "" {
			if !h.Runtime.Crypto.Enabled() {
				return nil, response.BadRequest(c, "crypto.encryption_key is needed to keep an upstream's password")
			}

			if up.Password, err = h.Runtime.Crypto.Encrypt(*ch.Password); err != nil {
				return nil, response.Internal(c, err)
			}
		}
	}

	if err := h.planKey(c, up, ch); err != nil {
		return nil, err
	}

	return &upstreamPlan{set: up}, nil
}

// planKey sets the keys an OS mirror's upstream signs with, given or fetched from where the upstream publishes them,
// and whether its indexes are signed again, which needs those keys.
func (h *Handler) planKey(c fiber.Ctx, up *mirrormodel.Upstream, ch upstreamChange) error {
	if ch.KeyURL != nil && *ch.KeyURL != "" {
		if ch.Key != nil {
			return response.BadRequest(c, "the upstream's key is given or fetched, not both")
		}

		if h.Mirror == nil {
			return response.Internal(c, errors.New("no mirror to fetch the upstream's key with"))
		}

		data, err := h.Mirror.FetchKey(c.Context(), up, strings.TrimSpace(*ch.KeyURL))
		if err != nil {
			return response.BadRequest(c, "fetching the upstream's key: "+err.Error())
		}

		key := string(data)
		ch.Key = &key
	}

	if ch.Key != nil {
		up.Key = ""
		if strings.TrimSpace(*ch.Key) != "" {
			ring, err := pgp.ParseKeyring([]byte(*ch.Key))
			if err != nil {
				return response.BadRequest(c, "the upstream's key: "+err.Error())
			}

			// apk signs its index with RSA keys kept as PEM, the other formats with OpenPGP keys.
			if ring.IsRSA() != (up.Format == "apk") {
				return response.BadRequest(c, "the upstream's key: apk's are RSA public keys in PEM, the other "+
					"formats' OpenPGP public keys")
			}

			if up.Key, err = ring.Armored(); err != nil {
				return response.Internal(c, err)
			}
		}
	}

	if ch.Resign != nil {
		up.Resign = *ch.Resign
	}

	if up.Resign && !slices.Contains(mirror.ResignFormats, up.Format) {
		return response.BadRequest(c, "a mirror signs the indexes of "+strings.Join(mirror.ResignFormats, ", ")+
			" again, not of "+up.Format)
	}

	if up.Resign && up.Key == "" {
		return response.BadRequest(c, "signing the upstream's indexes again needs the keys it signs them with, "+
			"upstream_key or upstream_key_url")
	}

	return nil
}

// resignKey gives a mirror that signs its upstream's indexes again a key of its own when it has none, the one ref
// names or the project's default.
func (h *Handler) resignKey(c fiber.Ctx, r *repomodel.Repo, p *upstreamPlan, ref string) error {
	if p == nil || p.set == nil || !p.set.Resign {
		return nil
	}

	// What the upstream serves is signed with a project key, so who sets it up needs authority over the keys.
	if err := needKeys(c); err != nil {
		return err
	}

	var key *keymodel.Key
	var err error
	switch {
	case ref != "" || r.SigningKeyID == "":
		key, err = h.key(c, ref)
	case p.set.Format == "apk":
		key, err = h.keyIn(c, r.ProjectID, r.SigningKey)
	default:
		return nil
	}

	if err != nil {
		return err
	}

	// apk's index is signed with the key's RSA half.
	if p.set.Format == "apk" && !IsRSA(key) {
		return response.BadRequest(c, fmt.Sprintf("an apk mirror signs its index with an RSA key, %s is %s",
			key.Name, key.Algorithm))
	}

	r.SigningKeyID, r.SigningKey, r.SigningKeyFingerprint = key.ID, key.Name, key.Fingerprint

	return nil
}

// needKeys refuses a caller who cannot write the project's signing keys: a mirror that signs its upstream's indexes
// again gets whatever its upstream and the keys it trusts there serve signed with a key of the project.
func needKeys(c fiber.Ctx) error {
	if domain.GetRequestContext(c).Can(permission.ResourceKeys, permission.ActionWrite) {
		return nil
	}

	return response.Forbidden(c, "a mirror that signs its upstream's indexes again is set up with keys:write")
}

// applyUpstream writes a plan of planUpstream.
func (h *Handler) applyUpstream(c fiber.Ctx, r *repomodel.Repo, p *upstreamPlan) error {
	if p == nil {
		return nil
	}

	if p.set == nil {
		if err := h.Runtime.Store.Mirror.DeleteUpstream(c.Context(), r.ID, p.drop); err != nil {
			return response.Internal(c, err)
		}

		return nil
	}

	if err := h.Runtime.Store.Mirror.SetUpstream(c.Context(), p.set); err != nil {
		return response.Internal(c, err)
	}

	return nil
}

// protectedTag is a tag or a glob of tags: letters, digits, . _ - and the glob's * and ?.
var protectedTag = regexp.MustCompile(`^[A-Za-z0-9_*?][A-Za-z0-9._*?-]{0,127}$`)

// checkProtected cleans the tags an OCI repository's retention never drops: once each, sorted.
func checkProtected(t repomodel.Type, in []string) ([]string, error) {
	if t != repomodel.OCI {
		return nil, errors.New("protected tags are an OCI repository's")
	}

	out := []string{}
	for _, tag := range in {
		tag = strings.TrimSpace(tag)
		if tag == "" {
			continue
		}

		if !protectedTag.MatchString(tag) {
			return nil, fmt.Errorf("%q is neither a tag nor a glob of tags as release-*", tag)
		}

		out = append(out, tag)
	}

	slices.Sort(out)

	return slices.Compact(out), nil
}

// privateName is an npm name or a scope standing for every name under it.
var privateName = regexp.MustCompile(`^@[a-z0-9-~][a-z0-9-._~]*$`)

// checkPrivate cleans the names kept from an upstream: once each, sorted, each a package name, an npm scope, or a
// Python project name normalized, one ending in * for every name it begins.
func checkPrivate(t repomodel.Type, in []string) ([]string, error) {
	out := []string{}
	for _, n := range in {
		n = strings.TrimSpace(n)
		if t == repomodel.PyPI {
			prefix, wild := strings.CutSuffix(n, "*")
			n = mirror.PyPINormalize(prefix)
			if n != "" && !mirror.PyPIName.MatchString(strings.TrimSuffix(n, "-")) {
				return nil, fmt.Errorf("%q is not a project name, or one ending in * as acme-*", prefix)
			}

			if wild {
				n += "*"
			}
		}

		if n == "" || slices.Contains(out, n) {
			continue
		}

		if t != repomodel.PyPI && !privateName.MatchString(n) && !mirror.NPMName.MatchString(n) {
			return nil, fmt.Errorf("%q is neither a package name nor a scope as @acme", n)
		}

		out = append(out, n)
	}

	slices.Sort(out)

	return out, nil
}
