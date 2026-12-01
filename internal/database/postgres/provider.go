package postgres

import (
	"github.com/yousysadmin/pkgyard/internal/database"
	"github.com/yousysadmin/pkgyard/internal/domain/accesstoken"
	"github.com/yousysadmin/pkgyard/internal/domain/audit"
	"github.com/yousysadmin/pkgyard/internal/domain/mirror"
	"github.com/yousysadmin/pkgyard/internal/domain/npm"
	"github.com/yousysadmin/pkgyard/internal/domain/oci"
	"github.com/yousysadmin/pkgyard/internal/domain/passkey"
	"github.com/yousysadmin/pkgyard/internal/domain/pkg"
	"github.com/yousysadmin/pkgyard/internal/domain/project"
	"github.com/yousysadmin/pkgyard/internal/domain/publish"
	"github.com/yousysadmin/pkgyard/internal/domain/repo"
	"github.com/yousysadmin/pkgyard/internal/domain/serviceaccount"
	"github.com/yousysadmin/pkgyard/internal/domain/session"
	"github.com/yousysadmin/pkgyard/internal/domain/signingkey"
	"github.com/yousysadmin/pkgyard/internal/domain/store"
	"github.com/yousysadmin/pkgyard/internal/domain/user"
	"github.com/yousysadmin/pkgyard/internal/domain/webhook"
)

// BindStore wires the per-domain stores into the aggregate Store that handlers depend on, each through bind, so a
// store added here cannot miss the replicas.
func BindStore(p *Postgres) *store.Store {
	return &store.Store{
		User:           bind(p, user.NewStore(p.db)),
		Session:        bind(p, session.NewStore(p.db)),
		Passkey:        bind(p, passkey.NewStore(p.db)),
		Project:        bind(p, project.NewStore(p.db)),
		Audit:          bind(p, audit.NewStore(p.db)),
		ServiceAccount: bind(p, serviceaccount.NewStore(p.db)),
		Repo:           bind(p, repo.NewStore(p.db)),
		Package:        bind(p, pkg.NewStore(p.db)),
		SigningKey:     bind(p, signingkey.NewStore(p.db)),
		Publish:        bind(p, publish.NewStore(p.db)),
		AccessToken:    bind(p, accesstoken.NewStore(p.db)),
		Webhook:        bind(p, webhook.NewStore(p.db)),
		Mirror:         bind(p, mirror.NewStore(p.db)),
		NPM:            bind(p, npm.NewStore(p.db)),
		OCI:            bind(p, oci.NewStore(p.db)),
	}
}

// bind sends a store's lag tolerant reads to the replicas when OpenReplicas found any.
func bind[S interface{ SetReader(database.Reader) }](p *Postgres, s S) S {
	if p.replicas != nil {
		s.SetReader(p.replicas)
	}

	return s
}
