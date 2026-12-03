package oci

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/yousysadmin/pkgyard/internal/core/env"
	"github.com/yousysadmin/pkgyard/internal/core/metrics"
	"github.com/yousysadmin/pkgyard/internal/core/response"
	"github.com/yousysadmin/pkgyard/internal/domain/mirror"
	mirrormodel "github.com/yousysadmin/pkgyard/internal/models/mirror"
	ocimodel "github.com/yousysadmin/pkgyard/internal/models/oci"
)

// Syncs counts the sync rules run, by how they ended: ok or failed.
var Syncs = metrics.NewCounter("pkgyard_oci_sync_runs_total", "OCI mirror sync rules run, by result.", "result")

// The syncer's pace: how often it looks for due rules, how long a claim holds, how many rules a round takes.
const (
	syncInterval = time.Minute
	syncLease    = time.Hour
	syncBatch    = 4
)

// AllPlatforms is the platforms entry that takes every platform of a multi-architecture image.
const AllPlatforms = "all"

// Syncer runs the OCI mirrors' sync rules when they are due, fetching what each names through the mirror so it is
// cached and pinned before any machine pulls it. One per server, the rules claimed so servers share them.
type Syncer struct {
	rt     *env.Runtime
	mirror *mirror.Mirror
	wake   chan struct{}
}

// NewSyncer builds the syncer of rt, fetching through m.
func NewSyncer(rt *env.Runtime, m *mirror.Mirror) *Syncer {
	return &Syncer{rt: rt, mirror: m, wake: make(chan struct{}, 1)}
}

// Wake makes the syncer look for due rules now.
func (s *Syncer) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Run runs the due rules every minute, or when woken, until ctx ends.
func (s *Syncer) Run(ctx context.Context) {
	ticker := time.NewTicker(syncInterval)
	defer ticker.Stop()

	for {
		if _, err := s.Once(ctx); err != nil && ctx.Err() == nil {
			s.rt.Log.Warn("oci sync round failed", "err", err)
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-s.wake:
		}
	}
}

// Once claims the due rules and runs each, answering how many it ran.
func (s *Syncer) Once(ctx context.Context) (int, error) {
	rules, err := s.rt.Store.OCI.ClaimSyncRules(ctx, syncLease, syncBatch)
	if err != nil {
		return 0, err
	}

	for _, r := range rules {
		fetched, runErr := s.run(ctx, r)
		msg := ""
		result := "ok"
		if runErr != nil {
			msg, result = runErr.Error(), "failed"
			s.rt.Log.Warn("oci sync rule failed", "image", r.Image, "tags", r.Tags, "err", runErr)
		}

		Syncs.Add(result)
		if err := s.rt.Store.OCI.FinishSyncRule(ctx, r.ID, time.Now().UTC(), msg, fetched); err != nil {
			return 0, err
		}
	}

	return len(rules), nil
}

// run fetches what a rule names: its tags, the newest keep of a glob's matches, each tag's manifest, the manifests
// of the platforms chosen for an index, and every config and layer, then pins them all. It answers the tags fetched
// and the first failure, the other tags still fetched.
func (s *Syncer) run(ctx context.Context, r *ocimodel.SyncRule) ([]string, error) {
	up, err := s.rt.Store.Mirror.Upstream(ctx, r.RepoID, Format)
	if err != nil {
		return nil, err
	}

	if up == nil {
		return nil, errors.New("the repository mirrors no upstream any more")
	}

	tags := []string{r.Tags}
	if isGlob(r.Tags) {
		if tags, err = s.matching(ctx, up, r); err != nil {
			return nil, err
		}

		if len(tags) == 0 {
			return nil, fmt.Errorf("the upstream has no tag of %s matching %s", r.Image, r.Tags)
		}
	}

	var fetched []string
	var first error
	for _, tag := range tags {
		paths, err := s.tag(ctx, up, r, tag)
		if err == nil {
			err = s.rt.Store.Mirror.Pin(ctx, r.RepoID, Format, paths)
		}

		if err != nil {
			if first == nil {
				first = fmt.Errorf("%s:%s: %w", r.Image, tag, err)
			}

			continue
		}

		fetched = append(fetched, tag)
	}

	return fetched, first
}

// matching are the upstream's tags of the image a rule's glob matches, the newest keep by a version sort.
func (s *Syncer) matching(ctx context.Context, up *mirrormodel.Upstream, r *ocimodel.SyncRule) ([]string, error) {
	_, raw, err := s.mirror.ReadFresh(ctx, up, "tags/"+r.Image, readMax)
	if err != nil {
		return nil, err
	}

	var list struct {
		Tags []string `json:"tags"`
	}
	if err := response.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("the upstream's tag list: %w", err)
	}

	var out []string
	for _, t := range list.Tags {
		if ok, _ := path.Match(r.Tags, t); ok {
			out = append(out, t)
		}
	}

	slices.SortFunc(out, func(a, b string) int { return compareVersions(b, a) })

	return out[:min(len(out), r.Keep)], nil
}

// tag fetches a tag's manifest, the children of the platforms chosen for an index, and their blobs, answering every
// path fetched.
func (s *Syncer) tag(ctx context.Context, up *mirrormodel.Upstream, r *ocimodel.SyncRule, tag string) ([]string,
	error,
) {
	paths := []string{}
	manifest := func(ref string) (*manifestBody, error) {
		// A tag is asked of the upstream each run, it may have moved. A digest is read through the cache.
		p := "manifests/" + r.Image + "/" + ref
		read := s.mirror.Read
		if _, isDigest := digestHex(ref); !isDigest {
			read = s.mirror.ReadFresh
		}

		e, raw, err := read(ctx, up, p, readMax)
		if err != nil {
			return nil, err
		}

		if hex, ok := digestHex(ref); ok && e.BlobHash != hex {
			return nil, fmt.Errorf("the upstream sent something else than %s", ref)
		}

		var mb manifestBody
		if err := response.Unmarshal(raw, &mb); err != nil {
			return nil, fmt.Errorf("the manifest %s: %w", ref, err)
		}

		paths = append(paths, p)
		if _, isDigest := digestHex(ref); !isDigest {
			byDigest := "manifests/" + r.Image + "/sha256:" + e.BlobHash
			if err := s.mirror.Alias(ctx, up, e, byDigest); err != nil {
				return nil, err
			}

			paths = append(paths, byDigest)
		}

		return &mb, nil
	}

	top, err := manifest(tag)
	if err != nil {
		return nil, err
	}

	images := []*manifestBody{top}
	for _, d := range top.Manifests {
		if d.Platform == nil || !wanted(r.Platforms, *d.Platform) {
			continue
		}

		if _, ok := digestHex(d.Digest); !ok {
			return nil, fmt.Errorf("a manifest's digest is not sha256: %s", d.Digest)
		}

		child, err := manifest(d.Digest)
		if err != nil {
			return nil, err
		}

		images = append(images, child)
	}

	for _, m := range images {
		var blobs []descriptor
		if m.Config != nil {
			blobs = append(blobs, *m.Config)
		}

		for _, d := range append(blobs, m.Layers...) {
			if len(d.URLs) > 0 {
				continue
			}

			hex, ok := digestHex(d.Digest)
			if !ok {
				return nil, fmt.Errorf("a blob's digest is not sha256: %s", d.Digest)
			}

			p := "blobs/" + r.Image + "/" + d.Digest
			e, err := s.mirror.Get(ctx, up, p)
			if err != nil {
				return nil, err
			}

			if e.Status != http.StatusOK {
				return nil, fmt.Errorf("the upstream has no blob %s", d.Digest)
			}

			if e.BlobHash != hex {
				return nil, fmt.Errorf("the upstream sent something else than %s", d.Digest)
			}

			paths = append(paths, p)
		}
	}

	return paths, nil
}

// readMax bounds a manifest or a tag list read whole.
const readMax = 16 << 20

// wanted reports whether a platform is one of a rule's, os/arch or os/arch/variant, every one for all.
func wanted(platforms []string, pl platform) bool {
	bare := platform{OS: pl.OS, Architecture: pl.Architecture}.String()
	for _, p := range platforms {
		if p == AllPlatforms || p == bare || p == pl.String() {
			return true
		}
	}

	return false
}

// isGlob reports whether a rule's tags are a glob rather than one tag.
func isGlob(tags string) bool { return strings.ContainsAny(tags, "*?[") }

// compareVersions orders tags as versions: runs of digits by their number, the rest as text, 1.10 after 1.9.
func compareVersions(a, b string) int {
	pa, pb := splitVersion(a), splitVersion(b)
	for i := range min(len(pa), len(pb)) {
		if c := compareRun(pa[i], pb[i]); c != 0 {
			return c
		}
	}

	// A tag that goes on, 1.27-alpine, comes before the bare one, 1.27, the release itself.
	return len(pb) - len(pa)
}

// compareRun orders two runs of a tag: numbers of any length by their value, the longer one larger once leading
// zeros are trimmed, anything else as text.
func compareRun(a, b string) int {
	if isDigit(a[0]) && isDigit(b[0]) {
		a, b = strings.TrimLeft(a, "0"), strings.TrimLeft(b, "0")

		return cmp.Or(cmp.Compare(len(a), len(b)), strings.Compare(a, b))
	}

	return strings.Compare(a, b)
}

func isDigit(b byte) bool { return '0' <= b && b <= '9' }

// splitVersion cuts a tag into runs of digits and runs of the rest.
func splitVersion(s string) []string {
	var out []string
	for i := 0; i < len(s); {
		j := i + 1
		digit := isDigit(s[i])
		for j < len(s) && isDigit(s[j]) == digit {
			j++
		}

		out = append(out, s[i:j])
		i = j
	}

	return out
}
