// Package publish builds the indexes of the repositories: a dist asked for after a package came or went is built
// from every package it holds, signed with its repository's key, stored in the blob store and served in place of
// the index it had, all at once. Any number of servers run a publisher, a request is claimed by one.
package publish

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/yousysadmin/pkgyard/internal/core/env"
	"github.com/yousysadmin/pkgyard/internal/core/eventbus"
	"github.com/yousysadmin/pkgyard/internal/core/metrics"
	"github.com/yousysadmin/pkgyard/internal/domain/repo"
	"github.com/yousysadmin/pkgyard/internal/domain/signingkey"
	"github.com/yousysadmin/pkgyard/internal/domain/store"
	repomodel "github.com/yousysadmin/pkgyard/internal/models/repo"
	"github.com/yousysadmin/pkgyard/internal/pkgformat"
	"github.com/yousysadmin/pkgyard/internal/pkgformat/formats"
)

// EventPublished is a dist whose index was built, EventFailed one whose build failed, told on every try.
const (
	EventPublished = "repo.published"
	EventFailed    = "repo.publish_failed"
)

// How the publisher paces itself: it looks every interval without being woken, holds a request for lease while it
// builds it, and takes a few at a time.
const (
	interval = 5 * time.Second
	lease    = 5 * time.Minute
	batch    = 10
)

// Publisher builds the requested indexes.
type Publisher struct {
	rt   *env.Runtime
	wake chan struct{}
}

// New makes a publisher over the runtime's stores, blob store and keys.
func New(rt *env.Runtime) *Publisher {
	return &Publisher{rt: rt, wake: make(chan struct{}, 1)}
}

// Wake tells the publisher a request is waiting, it looks once the request has been still for publish.debounce.
func (p *Publisher) Wake() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// Run builds what is asked for until ctx ends.
func (p *Publisher) Run(ctx context.Context) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		if _, err := p.Once(ctx); err != nil && ctx.Err() == nil {
			p.rt.Log.Warn("publish round failed", "err", err)
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-p.wake:
			// The request just made is due once it has been still that long, a burst of uploads is built once.
			select {
			case <-ctx.Done():
				return
			case <-time.After(p.rt.Config.Publish.Debounce + 100*time.Millisecond):
			}
		}
	}
}

// Once claims the due requests and builds each, answering how many it built.
func (p *Publisher) Once(ctx context.Context) (int, error) {
	now := time.Now().UTC()
	claims, err := p.rt.Store.Publish.Claim(ctx, now.Add(-p.rt.Config.Publish.Debounce), lease, batch)
	if err != nil {
		return 0, err
	}

	built := 0
	for _, req := range claims {
		if err := p.Build(ctx, req.RepoID, req.Format, req.Dist); err != nil {
			metrics.IndexesPublished.Add("failed")
			p.rt.Log.Warn("publish failed", "repo", req.RepoID, "format", req.Format, "dist", req.Dist, "attempt", req.Attempts+1, "err", err)
			if err := p.rt.Store.Publish.Failed(ctx, req, err.Error(), time.Now().UTC().Add(backoff(req.Attempts))); err != nil {
				return built, err
			}

			p.failed(ctx, req, err)

			continue
		}

		if err := p.rt.Store.Publish.Done(ctx, req); err != nil {
			return built, err
		}

		metrics.IndexesPublished.Add("ok")
		built++
	}

	return built, nil
}

// failed tells of a publish that failed, with why and how many times it did.
func (p *Publisher) failed(ctx context.Context, req store.PublishRequest, cause error) {
	r, err := p.rt.Store.Repo.Get(ctx, req.RepoID)
	if err != nil || r == nil {
		return
	}

	p.rt.Events.Publish(eventbus.Event{Type: EventFailed, RepoID: r.ID, Repo: r.Name, ProjectID: r.ProjectID,
		Payload: map[string]any{"format": req.Format, "dist": req.Dist, "error": cause.Error(),
			"attempts": req.Attempts + 1}})
}

// backoff is how long a failed request waits before the next try: ten seconds, doubled each time, ten minutes at most.
func backoff(attempts int) time.Duration {
	d := 10 * time.Second
	for range min(attempts, 6) {
		d *= 2
	}

	return min(d, 10*time.Minute)
}

// Build builds the index of one dist of a format and serves it in place of the one it had. A dist without packages
// has its index removed.
func (p *Publisher) Build(ctx context.Context, repoID, formatName, dist string) error {
	st := p.rt.Store
	r, err := st.Repo.Get(ctx, repoID)
	if err != nil || r == nil {
		return err
	}

	// npm and the mirrored formats are served without an index of the publisher's.
	format, ok := formats.Get(formatName)
	if !ok {
		return nil
	}

	pkgs, err := st.Package.InDist(ctx, r.ID, formatName, dist)
	if err != nil {
		return err
	}

	// A snapshot keeps what it was made with, retention leaves it be.
	frozen, err := st.Package.Snapshot(ctx, r.ID, formatName, dist)
	if err != nil {
		return err
	}

	if r.KeepVersions > 0 && frozen == nil {
		if pkgs, err = p.prune(ctx, r, format, pkgs); err != nil {
			return err
		}
	}

	if len(pkgs) == 0 {
		return st.Publish.Replace(ctx, r.ID, formatName, dist, nil)
	}

	signer, err := signingkey.Signer(ctx, p.rt, r.SigningKeyID)
	if err != nil {
		return err
	}

	in := pkgformat.IndexInput{Repo: r.Name, Origin: r.Project, Dist: dist, Arches: repo.FormatArches(r, format), Signer: signer,
		Now: time.Now().UTC()}
	for _, k := range pkgs {
		ip := pkgformat.IndexPackage{Name: k.Name, Version: k.Version, Arch: k.Arch, Summary: k.Summary, Path: k.Path, Size: k.Size,
			MD5: k.MD5, SHA1: k.SHA1, SHA256: k.BlobHash, SHA512: k.SHA512, Fields: k.Fields}
		ip.Dist, ip.Component = k.Dist, k.Component
		in.Packages = append(in.Packages, ip)
	}

	files, err := format.Index(in)
	if err != nil {
		return err
	}

	if len(files) == 0 {
		return errors.New("the index came out empty")
	}

	stored := make([]store.IndexFile, 0, len(files))
	for _, f := range files {
		hash, size, err := p.rt.Blob.Put(ctx, bytes.NewReader(f.Data))
		if err != nil {
			return err
		}

		stored = append(stored, store.IndexFile{Format: formatName, Dist: dist, Path: f.Path, BlobHash: hash, Size: size, PublishedAt: in.Now})
	}

	if err := st.Publish.Replace(ctx, r.ID, formatName, dist, stored); err != nil {
		return err
	}

	p.rt.Events.Publish(eventbus.Event{Type: EventPublished, RepoID: r.ID, Repo: r.Name, ProjectID: r.ProjectID,
		Payload: map[string]any{"format": formatName, "dist": dist, "packages": len(pkgs)}})

	return nil
}

// prune keeps the repository's keep_versions newest versions of each package, per component and architecture, by the
// format's own order of versions, and deletes the older ones. It answers what stays.
func (p *Publisher) prune(ctx context.Context, r *repomodel.Repo, format pkgformat.Format,
	pkgs []*repomodel.Package,
) ([]*repomodel.Package, error) {
	groups := map[string][]*repomodel.Package{}
	for _, k := range pkgs {
		key := k.Component + "\x00" + k.Name + "\x00" + k.Arch
		groups[key] = append(groups[key], k)
	}

	kept := make([]*repomodel.Package, 0, len(pkgs))
	for _, group := range groups {
		slices.SortFunc(group, func(a, b *repomodel.Package) int {
			return cmp.Or(-format.CompareVersions(a.Version, b.Version), b.CreatedAt.Compare(a.CreatedAt))
		})

		keep := min(r.KeepVersions, len(group))
		kept = append(kept, group[:keep]...)
		for _, old := range group[keep:] {
			if err := p.rt.Store.Package.Delete(ctx, old.ID); err != nil {
				return nil, err
			}

			p.rt.Log.Info("pruned an old version", "repo", r.Name, "package", old.Name, "version", old.Version,
				"arch", old.Arch, "dist", old.Dist)
			p.rt.Events.Publish(eventbus.Event{Type: "package.deleted", RepoID: r.ID, Repo: r.Name, ProjectID: r.ProjectID,
				Payload: map[string]any{"name": old.Name, "version": old.Version, "arch": old.Arch, "dist": old.Dist,
					"format": old.Format, "pruned": true}})
		}
	}

	slices.SortFunc(kept, func(a, b *repomodel.Package) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.Version, b.Version), cmp.Compare(a.Arch, b.Arch))
	})

	return kept, nil
}
