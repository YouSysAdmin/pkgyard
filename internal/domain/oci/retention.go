package oci

import (
	"context"
	"path"
	"time"

	"github.com/yousysadmin/pkgyard/internal/core/env"
	ocimodel "github.com/yousysadmin/pkgyard/internal/models/oci"
)

// untaggedGrace is how long an untagged manifest is kept, a push names its manifests before it tags them.
const untaggedGrace = 24 * time.Hour

// Retain applies the retention of every OCI repository that has it on: each image keeps its newest tags, by when
// they were pushed, and those protected, then the manifests nothing names any more go, a tag, an index kept, or a
// subject kept for a signature, once they are a day old. It answers how many tags and manifests went.
func Retain(ctx context.Context, rt *env.Runtime, now time.Time) (int, error) {
	repos, err := rt.Store.OCI.Retained(ctx)
	if err != nil {
		return 0, err
	}

	total := 0
	for _, r := range repos {
		n, err := retain(ctx, rt, r.RepoID, r.Keep, r.Protected, now)
		total += n
		if err != nil {
			return total, err
		}
	}

	return total, nil
}

func retain(ctx context.Context, rt *env.Runtime, repoID string, keep int, protected []string,
	now time.Time,
) (int, error) {
	st := rt.Store.OCI
	tags, err := st.TagList(ctx, repoID, nil)
	if err != nil {
		return 0, err
	}

	dropped := 0
	kept := map[string]int{}
	tagged := map[string]bool{}
	for _, t := range tags {
		if isProtected(t.Tag, protected) || kept[t.Image] < keep {
			if !isProtected(t.Tag, protected) {
				kept[t.Image]++
			}

			tagged[t.Image+"\x00"+t.Digest] = true

			continue
		}

		if _, err := st.DeleteTag(ctx, repoID, t.Image, t.Tag); err != nil {
			return dropped, err
		}

		dropped++
	}

	manifests, err := st.Manifests(ctx, repoID)
	if err != nil {
		return dropped, err
	}

	for _, m := range unnamed(manifests, tagged) {
		if now.Sub(m.CreatedAt) < untaggedGrace {
			continue
		}

		if _, err := st.DeleteManifest(ctx, repoID, m.Image, m.Digest); err != nil {
			return dropped, err
		}

		dropped++
	}

	return dropped, nil
}

// unnamed are the manifests no tag points at, no index kept names and no kept manifest is the subject of.
func unnamed(manifests []*ocimodel.Manifest, tagged map[string]bool) []*ocimodel.Manifest {
	key := func(m *ocimodel.Manifest, digest string) string { return m.Image + "\x00" + digest }
	named := map[string]bool{}
	for k := range tagged {
		named[k] = true
	}

	// An index names its children, a kept signature its subject keeps nothing, but a kept subject keeps the
	// signatures that refer to it: walk until nothing more is named.
	for changed := true; changed; {
		changed = false
		for _, m := range manifests {
			if named[key(m, m.Digest)] {
				for _, child := range m.Children {
					if !named[key(m, child)] {
						named[key(m, child)], changed = true, true
					}
				}
			} else if m.Subject != "" && named[key(m, m.Subject)] {
				named[key(m, m.Digest)], changed = true, true
			}
		}
	}

	var out []*ocimodel.Manifest
	for _, m := range manifests {
		if !named[key(m, m.Digest)] {
			out = append(out, m)
		}
	}

	return out
}

// isProtected reports whether a tag matches a protected glob.
func isProtected(tag string, globs []string) bool {
	for _, g := range globs {
		if ok, _ := path.Match(g, tag); ok {
			return true
		}
	}

	return false
}
