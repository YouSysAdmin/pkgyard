package npm

import (
	"context"
	"database/sql"
	"time"

	"github.com/yousysadmin/pkgyard/internal/database"
)

// Store persists dist-tags.
type Store struct{ database.Base }

// NewStore binds the store to db.
func NewStore(db *sql.DB) *Store { return &Store{database.NewBase(db)} }

// Tags reads a package's dist-tags.
func (s *Store) Tags(ctx context.Context, repoID, name string) (map[string]string, error) {
	rows, err := s.Query(ctx, `SELECT tag, version FROM npm_dist_tags WHERE repo_id = ? AND name = ?`, repoID, name)
	if err != nil {
		return nil, err
	}

	defer func() { _ = rows.Close() }()

	out := map[string]string{}
	for rows.Next() {
		var tag, version string
		if err := rows.Scan(&tag, &version); err != nil {
			return nil, err
		}

		out[tag] = version
	}

	return out, rows.Err()
}

// SetTag points a tag at a version.
func (s *Store) SetTag(ctx context.Context, repoID, name, tag, version string) error {
	_, err := s.Exec(ctx, `
		INSERT INTO npm_dist_tags (repo_id, name, tag, version, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (repo_id, name, tag) DO UPDATE SET version = excluded.version, updated_at = excluded.updated_at`,
		repoID, name, tag, version, time.Now().UTC())

	return err
}

// DeleteTag removes a tag.
func (s *Store) DeleteTag(ctx context.Context, repoID, name, tag string) (bool, error) {
	n, err := database.Affected(s.Exec(ctx, `DELETE FROM npm_dist_tags WHERE repo_id = ? AND name = ? AND tag = ?`,
		repoID, name, tag))

	return n > 0, err
}

// DeleteTags removes every tag of a package.
func (s *Store) DeleteTags(ctx context.Context, repoID, name string) error {
	_, err := s.Exec(ctx, `DELETE FROM npm_dist_tags WHERE repo_id = ? AND name = ?`, repoID, name)

	return err
}
