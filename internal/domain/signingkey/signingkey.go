// Package signingkey serves a project's OpenPGP signing keys: made on the server or imported, the public half shown,
// the secret sealed and used by the publisher alone.
package signingkey

import (
	"context"
	"fmt"

	"github.com/yousysadmin/pkgyard/internal/core/env"
	"github.com/yousysadmin/pkgyard/internal/core/ids"
	"github.com/yousysadmin/pkgyard/internal/core/pgp"
	"github.com/yousysadmin/pkgyard/internal/database"
	keymodel "github.com/yousysadmin/pkgyard/internal/models/signingkey"
)

// Handler serves the key routes.
type Handler struct {
	Runtime *env.Runtime
}

// Save seals a key's secret and stores it for the project.
func Save(ctx context.Context, rt *env.Runtime, projectID, name, userID string, key *pgp.Key) (*keymodel.Key, error) {
	public, err := key.PublicArmored()
	if err != nil {
		return nil, err
	}

	private, err := key.PrivateArmored()
	if err != nil {
		return nil, err
	}

	sealed, err := rt.Crypto.Encrypt(private)
	if err != nil {
		return nil, err
	}

	k := &keymodel.Key{ID: ids.New(), ProjectID: projectID, Name: name, Algorithm: key.Algorithm(),
		Fingerprint: key.Fingerprint(), Identity: key.Identity(), PublicKey: public}
	if err := rt.Store.SigningKey.Create(ctx, k, sealed, userID); err != nil {
		return nil, err
	}

	return k, nil
}

// Generate makes a key with the configured algorithm, named for the project.
func Generate(rt *env.Runtime, project string) (*pgp.Key, error) {
	return pgp.Generate("pkgyard "+project, "", rt.Config.Signing.Algorithm)
}

// Default is the project's default key, made on first need. Two requests making it at once both end with the one
// that was stored first.
func Default(ctx context.Context, rt *env.Runtime, projectID, project, userID string) (*keymodel.Key, error) {
	if k, err := rt.Store.SigningKey.Find(ctx, projectID, keymodel.DefaultName); err != nil || k != nil {
		return k, err
	}

	key, err := Generate(rt, project)
	if err != nil {
		return nil, err
	}

	k, err := Save(ctx, rt, projectID, keymodel.DefaultName, userID, key)
	if database.UniqueViolation(err, "") {
		return rt.Store.SigningKey.Find(ctx, projectID, keymodel.DefaultName)
	}

	return k, err
}

// Signer opens a key's secret for signing.
func Signer(ctx context.Context, rt *env.Runtime, id string) (*pgp.Key, error) {
	sealed, err := rt.Store.SigningKey.Sealed(ctx, id)
	if err != nil {
		return nil, err
	}

	if sealed == "" {
		return nil, fmt.Errorf("signing key %s is gone", id)
	}

	private, err := rt.Crypto.Decrypt(sealed)
	if err != nil {
		return nil, fmt.Errorf("opening signing key %s, is crypto.encryption_key the one it was stored with: %w", id, err)
	}

	return pgp.Parse(private)
}
