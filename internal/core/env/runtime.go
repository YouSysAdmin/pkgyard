package env

import (
	"log/slog"

	"github.com/yousysadmin/pkgyard/internal/core/blob"
	"github.com/yousysadmin/pkgyard/internal/core/crypto"
	"github.com/yousysadmin/pkgyard/internal/core/eventbus"
	"github.com/yousysadmin/pkgyard/internal/database"
	"github.com/yousysadmin/pkgyard/internal/domain/store"
)

// Runtime is the server-scoped bag of dependencies, built once in servercli/serve.go and handed to every domain
// Handler.
type Runtime struct {
	Config *Config
	Log    *slog.Logger
	DB     database.Database
	Store  *store.Store
	Crypto *crypto.Service
	Blob   blob.Store
	Events *eventbus.Bus

	// Publisher builds the indexes. Nil in a test that builds them by hand.
	Publisher Waker

	// Webhooks posts the webhook deliveries, set by the first that builds it, serve or the routes.
	Webhooks Waker

	// Syncer fetches what the OCI mirrors' sync rules name ahead of any pull. Nil in a test that runs it by hand.
	Syncer Waker

	// Refresher keeps the OS mirrors' indexes fresh. Nil in a test that runs it by hand.
	Refresher Waker
}

// Waker is told that a request is waiting, so it looks sooner than its next round.
type Waker interface{ Wake() }

// WakeRefresher tells the refresher, when there is one, that a mirror's refresh is due now.
func (rt *Runtime) WakeRefresher() {
	if rt.Refresher != nil {
		rt.Refresher.Wake()
	}
}

// WakeSyncer tells the syncer, when there is one, that a rule is due now.
func (rt *Runtime) WakeSyncer() {
	if rt.Syncer != nil {
		rt.Syncer.Wake()
	}
}

// WakePublisher tells the publisher, when there is one, that a dist was asked for.
func (rt *Runtime) WakePublisher() {
	if rt.Publisher != nil {
		rt.Publisher.Wake()
	}
}
