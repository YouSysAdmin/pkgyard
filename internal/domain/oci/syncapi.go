package oci

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/ids"
	"github.com/yousysadmin/pkgyard/internal/core/response"
	"github.com/yousysadmin/pkgyard/internal/core/validation"
	"github.com/yousysadmin/pkgyard/internal/database"
	"github.com/yousysadmin/pkgyard/internal/domain"
	mirrormodel "github.com/yousysadmin/pkgyard/internal/models/mirror"
	ocimodel "github.com/yousysadmin/pkgyard/internal/models/oci"
	repomodel "github.com/yousysadmin/pkgyard/internal/models/repo"
)

// DefaultSyncPlatforms are what a rule fetches of a multi-architecture image when it names none.
var DefaultSyncPlatforms = []string{"linux/amd64", "linux/arm64"}

// syncInput is a new sync rule: the upstream's image, a tag or a glob, how many of a glob's newest matches, the
// platforms of a multi-architecture image, how many hours apart it runs.
type syncInput struct {
	Image      string   `json:"image"       validate:"required,max=255"`
	Tags       string   `json:"tags"        validate:"required,max=128"`
	Keep       int      `json:"keep"        validate:"min=0,max=100"`
	Platforms  []string `json:"platforms"   validate:"max=16"`
	EveryHours int      `json:"every_hours" validate:"min=0,max=720"`
}

// SyncRulesResponse are a mirror's sync rules.
type SyncRulesResponse struct {
	Rules []*ocimodel.SyncRule `json:"rules"`
}

// SyncRuleResponse is one sync rule.
type SyncRuleResponse struct {
	Rule *ocimodel.SyncRule `json:"rule"`
}

var (
	tagGlob    = regexp.MustCompile(`^[A-Za-z0-9_*?][A-Za-z0-9._*?-]{0,127}$`)
	platformRe = regexp.MustCompile(`^[a-z0-9]+/[a-z0-9_]+(/[a-z0-9]+)?$`)
)

// SyncRules lists an OCI mirror's sync rules.
func (h *Handler) SyncRules(c fiber.Ctx) error {
	r, _, err := h.loadMirror(c)
	if err != nil {
		return err
	}

	rules, err := h.Runtime.Store.OCI.SyncRules(c.Context(), r.ID)
	if err != nil {
		return response.Internal(c, err)
	}

	if rules == nil {
		rules = []*ocimodel.SyncRule{}
	}

	return response.Success(c, SyncRulesResponse{Rules: rules})
}

// CreateSync adds a sync rule to an OCI mirror, due at once.
func (h *Handler) CreateSync(c fiber.Ctx) error {
	r, up, err := h.loadMirror(c)
	if err != nil {
		return err
	}

	in, ok, resp := validation.Bind[syncInput](c)
	if !ok {
		return resp
	}

	now := time.Now().UTC()
	rule := &ocimodel.SyncRule{ID: ids.New(), RepoID: r.ID, NextRunAt: now, LastFetched: []string{},
		CreatedBy: domain.GetRequestContext(c).User.Email, CreatedAt: now}
	if msg := applySync(up, rule, in); msg != "" {
		return response.BadRequest(c, msg)
	}

	if err := h.Runtime.Store.OCI.CreateSyncRule(c.Context(), rule); err != nil {
		if database.UniqueViolation(err, "") {
			return response.Conflict(c, "the mirror syncs "+rule.Image+":"+rule.Tags+" already")
		}

		return response.Internal(c, err)
	}

	h.Runtime.WakeSyncer()

	return response.Created(c, SyncRuleResponse{Rule: rule})
}

// syncUpdate is what a request changes of a sync rule, nil for what it leaves.
type syncUpdate struct {
	Image      *string   `json:"image"       validate:"omitempty,max=255"`
	Tags       *string   `json:"tags"        validate:"omitempty,max=128"`
	Keep       *int      `json:"keep"        validate:"omitempty,min=0,max=100"`
	Platforms  *[]string `json:"platforms"   validate:"omitempty,max=16"`
	EveryHours *int      `json:"every_hours" validate:"omitempty,min=0,max=720"`
}

// UpdateSync changes a sync rule, run at once with what it names now, what it fetched before released to eviction.
func (h *Handler) UpdateSync(c fiber.Ctx) error {
	r, up, err := h.loadMirror(c)
	if err != nil {
		return err
	}

	ch, ok, resp := validation.Bind[syncUpdate](c)
	if !ok {
		return resp
	}

	ctx := c.Context()
	rule, err := h.syncRule(c, r.ID)
	if err != nil {
		return err
	}

	in := syncInput{Image: rule.Image, Tags: rule.Tags, Keep: rule.Keep, Platforms: rule.Platforms,
		EveryHours: rule.EverySecs / 3600}
	if ch.Image != nil {
		in.Image = *ch.Image
	}

	if ch.Tags != nil {
		in.Tags = *ch.Tags
	}

	if ch.Keep != nil {
		in.Keep = *ch.Keep
	}

	if ch.Platforms != nil {
		in.Platforms = *ch.Platforms
	}

	if ch.EveryHours != nil {
		in.EveryHours = *ch.EveryHours
	}

	before := rule.Image
	if msg := applySync(up, rule, in); msg != "" {
		return response.BadRequest(c, msg)
	}

	rule.NextRunAt = time.Now().UTC()
	if err := h.Runtime.Store.OCI.UpdateSyncRule(ctx, rule); err != nil {
		if database.UniqueViolation(err, "") {
			return response.Conflict(c, "the mirror syncs "+rule.Image+":"+rule.Tags+" already")
		}

		return response.Internal(c, err)
	}

	// What the rule fetched before is pinned no more, the rule runs at once and pins what it names now.
	if err := h.release(c, r.ID, before); err != nil {
		return err
	}

	h.Runtime.WakeSyncer()

	return response.Success(c, SyncRuleResponse{Rule: rule})
}

// applySync sets a rule from what a request says, the defaults where it says nothing, answering why it is refused.
func applySync(up *mirrormodel.Upstream, rule *ocimodel.SyncRule, in syncInput) string {
	image := upstreamImage(up, strings.Trim(strings.TrimSpace(in.Image), "/"))
	if !validImage(image) {
		return "the image is named as the upstream names it, lowercase, as library/nginx"
	}

	tags := strings.TrimSpace(in.Tags)
	if !tagGlob.MatchString(tags) {
		return "tags is a tag, as 1.27, or a glob of them, as 1.*"
	}

	rule.Image, rule.Tags, rule.Keep, rule.EverySecs = image, tags, in.Keep, in.EveryHours*3600
	rule.Keep = cmp.Or(rule.Keep, 5)

	if !isGlob(rule.Tags) {
		rule.Keep = 1
	}

	rule.EverySecs = cmp.Or(rule.EverySecs, 6*3600)

	rule.Platforms = DefaultSyncPlatforms
	if len(in.Platforms) > 0 {
		rule.Platforms = nil
		for _, p := range in.Platforms {
			p = strings.TrimSpace(p)
			if p != AllPlatforms && !platformRe.MatchString(p) {
				return "a platform is os/arch or os/arch/variant, as linux/arm64, or all"
			}

			if !slices.Contains(rule.Platforms, p) {
				rule.Platforms = append(rule.Platforms, p)
			}
		}
	}

	return ""
}

// syncRule reads the rule :id names of a repository, the 404 answered.
func (h *Handler) syncRule(c fiber.Ctx, repoID string) (*ocimodel.SyncRule, error) {
	rules, err := h.Runtime.Store.OCI.SyncRules(c.Context(), repoID)
	if err != nil {
		return nil, response.Internal(c, err)
	}

	for _, r := range rules {
		if r.ID == c.Params("id") {
			return r, nil
		}
	}

	return nil, response.NotFound(c, "sync rule not found")
}

// DeleteSync removes a sync rule, its image's cached files no longer pinned.
func (h *Handler) DeleteSync(c fiber.Ctx) error {
	r, _, err := h.loadMirror(c)
	if err != nil {
		return err
	}

	rule, err := h.Runtime.Store.OCI.DeleteSyncRule(c.Context(), r.ID, c.Params("id"))
	if err != nil {
		return response.Internal(c, err)
	}

	if rule == nil {
		return response.NotFound(c, "sync rule not found")
	}

	if err := h.release(c, r.ID, rule.Image); err != nil {
		return err
	}

	return response.NoContent(c)
}

// release gives an image's cached files back to eviction, those another rule fetched pinned again by it as it runs at
// once. The prefixes take the images under the image too, their rules run again as well.
func (h *Handler) release(c fiber.Ctx, repoID, image string) error {
	if err := h.Runtime.Store.Mirror.Unpin(c.Context(), repoID, Format, []string{"manifests/" + image + "/",
		"blobs/" + image + "/"}); err != nil {
		return response.Internal(c, err)
	}

	others, err := h.Runtime.Store.OCI.SyncRules(c.Context(), repoID)
	if err != nil {
		return response.Internal(c, err)
	}

	for _, o := range others {
		if o.Image == image || strings.HasPrefix(o.Image, image+"/") {
			if _, err := h.Runtime.Store.OCI.RunSyncRuleNow(c.Context(), repoID, o.ID); err != nil {
				return response.Internal(c, err)
			}

			h.Runtime.WakeSyncer()
		}
	}

	return nil
}

// RunSync makes a sync rule due now.
func (h *Handler) RunSync(c fiber.Ctx) error {
	r, _, err := h.loadMirror(c)
	if err != nil {
		return err
	}

	ok, err := h.Runtime.Store.OCI.RunSyncRuleNow(c.Context(), r.ID, c.Params("id"))
	if err != nil {
		return response.Internal(c, err)
	}

	if !ok {
		return response.NotFound(c, "sync rule not found")
	}

	h.Runtime.WakeSyncer()

	return response.NoContent(c)
}

// validImage reports whether an image's name is one of path components a registry takes.
func validImage(image string) bool {
	for c := range strings.SplitSeq(image, "/") {
		if !component.MatchString(c) {
			return false
		}
	}

	return image != ""
}

// loadMirror reads the OCI repository :repo names and its upstream, refusing one that mirrors nothing.
func (h *Handler) loadMirror(c fiber.Ctx) (*repomodel.Repo, *mirrormodel.Upstream, error) {
	r, err := h.load(c)
	if err != nil {
		return nil, nil, err
	}

	up, err := h.Runtime.Store.Mirror.Upstream(c.Context(), r.ID, Format)
	if err != nil {
		return nil, nil, response.Internal(c, err)
	}

	if up == nil {
		return nil, nil, response.BadRequest(c, "sync rules are an OCI mirror's, the repository has no upstream")
	}

	return r, up, nil
}
