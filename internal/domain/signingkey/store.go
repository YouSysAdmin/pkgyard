package signingkey

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/yousysadmin/pkgyard/internal/database"
	keymodel "github.com/yousysadmin/pkgyard/internal/models/signingkey"
)

// Store persists signing keys.
type Store struct{ database.Base }

// NewStore binds the store to db.
func NewStore(db *sql.DB) *Store { return &Store{database.NewBase(db)} }

const keySelect = `
SELECT
	k.id, k.project_id, k.name, k.algorithm, k.fingerprint, k.identity, k.public_key, COALESCE(u.email, ''),
	k.created_at, (SELECT COUNT(*) FROM repos r WHERE r.signing_key_id = k.id)
FROM signing_keys k
LEFT JOIN users u ON u.id = k.created_by`

func scanKey(row database.Scanner) (*keymodel.Key, error) {
	k := &keymodel.Key{}
	if err := row.Scan(&k.ID, &k.ProjectID, &k.Name, &k.Algorithm, &k.Fingerprint, &k.Identity, &k.PublicKey,
		&k.CreatedBy, &k.CreatedAt, &k.Repos); err != nil {
		return nil, err
	}

	return k, nil
}

// List returns a project's keys by name, every project's for an empty project.
func (s *Store) List(ctx context.Context, projectID string) ([]*keymodel.Key, error) {
	return database.List(ctx, s.Reader(true), scanKey, keySelect+`
		WHERE `+database.ProjectClause("k.project_id", false)+`
		ORDER BY k.name`,
		database.ProjectArgs(projectID)...)
}

// Get reads a key by id, (nil, nil) when missing.
func (s *Store) Get(ctx context.Context, id string) (*keymodel.Key, error) {
	return database.One(s.QueryRow(ctx, keySelect+` WHERE k.id = ?`, id), scanKey)
}

// Find reads a key of the project by id or name, (nil, nil) when missing.
func (s *Store) Find(ctx context.Context, projectID, ref string) (*keymodel.Key, error) {
	return database.One(s.QueryRow(ctx, keySelect+`
		WHERE k.project_id = ?
			AND (k.id::text = ? OR k.name = ?)
		LIMIT 1`,
		projectID, ref, ref), scanKey)
}

// Create stores a key with its sealed secret.
func (s *Store) Create(ctx context.Context, k *keymodel.Key, sealed, userID string) error {
	if k.CreatedAt.IsZero() {
		k.CreatedAt = time.Now().UTC()
	}

	_, err := s.Exec(ctx, `
		INSERT INTO signing_keys (id, project_id, name, algorithm, fingerprint, identity, public_key, private_key,
			created_by, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		k.ID, k.ProjectID, k.Name, k.Algorithm, k.Fingerprint, k.Identity, k.PublicKey, sealed,
		database.NullStr(userID), k.CreatedAt)

	return err
}

// Sealed reads a key's sealed secret, empty when the key is missing.
func (s *Store) Sealed(ctx context.Context, id string) (string, error) {
	var sealed string
	err := s.QueryRow(ctx, `SELECT private_key FROM signing_keys WHERE id = ?`, id).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}

	return sealed, err
}

// Delete removes a key.
func (s *Store) Delete(ctx context.Context, id string) error {
	_, err := s.Exec(ctx, `DELETE FROM signing_keys WHERE id = ?`, id)

	return err
}
