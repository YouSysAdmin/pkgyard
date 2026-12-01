package mirror

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/yousysadmin/pkgyard/internal/core/env"
	"github.com/yousysadmin/pkgyard/internal/core/metrics"
	mirrormodel "github.com/yousysadmin/pkgyard/internal/models/mirror"
)

// Refreshes counts the refreshes of OS mirrors run, by how they ended: ok or failed.
var Refreshes = metrics.NewCounter("pkgyard_mirror_refreshes_total", "OS mirror index refreshes run, by result.",
	"result")

// The refresher's pace: how often it looks for due refreshes, how long a claim holds, how many a round takes.
const (
	refreshInterval = time.Minute
	refreshLease    = time.Hour
	refreshBatch    = 4
)

// targetShape is what a target is in each format's words, the number of segments it has.
var targetShape = map[string]struct {
	segments int
	example  string
}{
	"apt":  {3, "bookworm/main/amd64"},
	"apk":  {3, "v3.20/main/x86_64"},
	"arch": {2, "core/x86_64"},
	"rpm":  {0, "9/BaseOS/x86_64/os"},
}

var targetSegment = regexp.MustCompile(`^[A-Za-z0-9._+-]+$`)

// CheckTarget refuses a target that is not one of the format's: dist/component/arch for apt, branch/repo/arch for
// apk, repo/arch for pacman, the path of a repodata directory's parent for rpm.
func CheckTarget(format, target string) error {
	shape, ok := targetShape[format]
	if !ok {
		return fmt.Errorf("%s has no indexes to refresh", format)
	}

	segs := strings.Split(target, "/")
	valid := shape.segments == 0 || len(segs) == shape.segments
	for _, s := range segs {
		valid = valid && targetSegment.MatchString(s) && s != "." && s != ".."
	}

	if !valid {
		return fmt.Errorf("%q is not a target of %s, as %s", target, format, shape.example)
	}

	return nil
}

// Refresher keeps the OS mirrors' indexes fresh: each due mirror's signed indexes fetched again, and what a client
// reads of them, all pinned so machines without a way out still read them. One per server, claimed so servers share.
type Refresher struct {
	rt     *env.Runtime
	mirror *Mirror
	wake   chan struct{}
}

// NewRefresher builds the refresher of rt, fetching through m.
func NewRefresher(rt *env.Runtime, m *Mirror) *Refresher {
	return &Refresher{rt: rt, mirror: m, wake: make(chan struct{}, 1)}
}

// Wake makes the refresher look for due refreshes now.
func (r *Refresher) Wake() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// Run runs the due refreshes every minute, or when woken, until ctx ends.
func (r *Refresher) Run(ctx context.Context) {
	ticker := time.NewTicker(refreshInterval)
	defer ticker.Stop()

	for {
		if _, err := r.Once(ctx); err != nil && ctx.Err() == nil {
			r.rt.Log.Warn("mirror refresh round failed", "err", err)
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-r.wake:
		}
	}
}

// Once claims the due refreshes and runs each, answering how many it ran.
func (r *Refresher) Once(ctx context.Context) (int, error) {
	due, err := r.rt.Store.Mirror.ClaimRefreshes(ctx, refreshLease, refreshBatch)
	if err != nil {
		return 0, err
	}

	for _, f := range due {
		fetched, runErr := r.run(ctx, f)
		msg, result := "", "ok"
		if runErr != nil {
			msg, result = runErr.Error(), "failed"
			r.rt.Log.Warn("mirror refresh failed", "repo", f.RepoID, "err", runErr)
		}

		Refreshes.Add(result)
		if err := r.rt.Store.Mirror.FinishRefresh(ctx, f.RepoID, time.Now().UTC(), msg, fetched); err != nil {
			return 0, err
		}
	}

	return len(due), nil
}

// run refreshes every target of a mirror, the first failure answered, the other targets still refreshed. What the
// targets pinned before is released, so the indexes by hash a newer index no longer names can go.
func (r *Refresher) run(ctx context.Context, f *mirrormodel.Refresh) (int, error) {
	ups, err := r.rt.Store.Mirror.Upstreams(ctx, f.RepoID)
	if err != nil {
		return 0, err
	}

	if len(ups) == 0 {
		return 0, errors.New("the repository mirrors nothing any more")
	}

	up := ups[0]
	t := &targetRun{r: r, up: up, read: map[string][]byte{}}
	var pinned, released []string
	var first error
	for _, target := range f.Targets {
		paths, prefixes, err := t.refresh(ctx, target)
		if err != nil {
			if first == nil {
				first = fmt.Errorf("%s: %w", target, err)
			}

			continue
		}

		// Two targets of one dist read its InRelease and translations both, each is counted once.
		for _, p := range paths {
			if !slices.Contains(pinned, p) {
				pinned = append(pinned, p)
			}
		}

		released = append(released, prefixes...)
	}

	// Every target's pins at once: two targets of one dist share its prefix.
	if err := r.rt.Store.Mirror.Unpin(ctx, up.RepoID, up.Format, released); err != nil {
		return 0, err
	}

	if err := r.rt.Store.Mirror.Pin(ctx, up.RepoID, up.Format, pinned); err != nil {
		return 0, err
	}

	return len(pinned), first
}

// targetRun is one run over a mirror's targets, a signed index fetched once however many targets read it.
type targetRun struct {
	r    *Refresher
	up   *mirrormodel.Upstream
	read map[string][]byte
}

// refresh fetches what a target reads, answering the paths fetched and the prefixes it pinned before.
func (t *targetRun) refresh(ctx context.Context, target string) ([]string, []string, error) {
	segs := strings.Split(target, "/")
	switch t.up.Format {
	case "apt":
		return t.apt(ctx, segs[0], segs[1], segs[2])
	case "rpm":
		return t.rpm(ctx, target)
	case "arch":
		db := segs[0] + "/os/" + segs[1] + "/" + segs[0] + ".db"
		paths, err := t.fresh(ctx, true, db, db+".sig")

		return paths, nil, err
	case "apk":
		paths, err := t.fresh(ctx, true, target+"/APKINDEX.tar.gz")

		return paths, nil, err
	}

	return nil, nil, fmt.Errorf("%s has no indexes to refresh", t.up.Format)
}

// releaseHash is a line of a Release's SHA256 section: the digest, the size, the path under the dist.
var releaseHash = regexp.MustCompile(`(?m)^ ([0-9a-f]{64})\s+\d+\s+(\S+)$`)

// apt fetches a dist's InRelease again, then the component's Packages and English translations of the architecture,
// by their hash when the dist serves them so, as apt reads them.
func (t *targetRun) apt(ctx context.Context, dist, component, arch string) ([]string, []string, error) {
	base := "dists/" + dist + "/"
	release, err := t.index(ctx, base+"InRelease")
	if err != nil {
		return nil, nil, err
	}

	byHash := strings.Contains(string(release), "\nAcquire-By-Hash: yes")
	sha256s := map[string]string{}
	section := string(release)
	if i := strings.Index(section, "\nSHA256:"); i >= 0 {
		section = section[i:]
	}

	for _, m := range releaseHash.FindAllStringSubmatch(section, -1) {
		if _, seen := sha256s[m[2]]; !seen {
			sha256s[m[2]] = m[1]
		}
	}

	paths := []string{base + "InRelease"}
	for _, stem := range []string{component + "/binary-" + arch + "/Packages", component + "/i18n/Translation-en"} {
		for _, ext := range []string{".xz", ".gz", ".bz2", ""} {
			hash, ok := sha256s[stem+ext]
			if !ok {
				continue
			}

			file := base + stem + ext
			if byHash {
				file = base + path.Dir(stem) + "/by-hash/SHA256/" + hash
			}

			got, err := t.fresh(ctx, false, file)
			if err != nil {
				return nil, nil, err
			}

			paths = append(paths, got...)

			break
		}
	}

	if len(paths) == 1 {
		return nil, nil, fmt.Errorf("%s has no Packages of %s for %s", dist, component, arch)
	}

	return paths, []string{base}, nil
}

// repomdData is a data element of repomd.xml: its type and where it is.
var repomdData = regexp.MustCompile(`(?s)<data type="([^"]+)">.*?<location href="([^"]+)"`)

// rpm fetches a repository's repomd.xml again, its signature when it has one, and what dnf reads of it, all but the
// file lists and the changelogs, large and read on demand.
func (t *targetRun) rpm(ctx context.Context, dir string) ([]string, []string, error) {
	repomd := dir + "/repodata/repomd.xml"
	body, err := t.index(ctx, repomd)
	if err != nil {
		return nil, nil, err
	}

	paths := []string{repomd}
	if sig, err := t.fresh(ctx, true, repomd+".asc"); err == nil {
		paths = append(paths, sig...)
	}

	for _, m := range repomdData.FindAllStringSubmatch(string(body), -1) {
		if strings.Contains(m[1], "filelists") || strings.HasPrefix(m[1], "other") {
			continue
		}

		// The upstream names the files, so they are held to its repodata: one elsewhere would be fetched off the
		// base path and stay pinned, since a later run releases repodata/ alone.
		p := dir + "/" + m[2]
		if !strings.HasPrefix(m[2], "repodata/") || !(osPolicy{"rpm"}).Allowed(p) {
			return nil, nil, fmt.Errorf("repomd.xml names %q, outside its repodata", m[2])
		}

		got, err := t.fresh(ctx, false, p)
		if err != nil {
			return nil, nil, err
		}

		paths = append(paths, got...)
	}

	return paths, []string{dir + "/repodata/"}, nil
}

// index fetches a signed index again, once a run, and reads it.
func (t *targetRun) index(ctx context.Context, p string) ([]byte, error) {
	if body, ok := t.read[p]; ok {
		return body, nil
	}

	e, err := t.r.mirror.Fetch(ctx, t.up, p)
	if err != nil {
		return nil, err
	}

	if e.Status != http.StatusOK {
		return nil, fmt.Errorf("the upstream has no %s", p)
	}

	rc, err := t.r.mirror.Open(ctx, e)
	if err != nil {
		return nil, err
	}

	defer func() { _ = rc.Close() }()

	body, err := io.ReadAll(io.LimitReader(rc, 64<<20))
	if err != nil {
		return nil, err
	}

	t.read[p] = body

	return body, nil
}

// fresh fetches paths, again when force, or through the cache for those named by their digest, a missing one an
// error unless it is a signature beside an index, which a repository may not have.
func (t *targetRun) fresh(ctx context.Context, force bool, paths ...string) ([]string, error) {
	var out []string
	for _, p := range paths {
		get := t.r.mirror.Get
		if force {
			get = t.r.mirror.Fetch
		}

		e, err := get(ctx, t.up, p)
		if err != nil {
			return nil, err
		}

		if e.Status != http.StatusOK {
			if strings.HasSuffix(p, ".sig") || strings.HasSuffix(p, ".asc") {
				continue
			}

			return nil, fmt.Errorf("the upstream has no %s", p)
		}

		out = append(out, p)
	}

	return out, nil
}
