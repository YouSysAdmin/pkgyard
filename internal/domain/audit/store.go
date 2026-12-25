package audit

import (
	"context"
	"database/sql"
	"time"

	"github.com/yousysadmin/pkgyard/internal/core/text"
	"github.com/yousysadmin/pkgyard/internal/database"
	"github.com/yousysadmin/pkgyard/internal/domain/store"
	auditmodel "github.com/yousysadmin/pkgyard/internal/models/audit"
)

// Store persists entries.
type Store struct{ database.Base }

// NewStore binds the store to db.
func NewStore(db *sql.DB) *Store { return &Store{database.NewBase(db)} }

const entrySelect = `
SELECT
	id, at, user_id, user_email, summary, outcome, error, action, method, path, target, status, remote_addr,
	detail, project_id, project
FROM audit_log`

func scanEntry(row database.Scanner) (*auditmodel.Entry, error) {
	e := &auditmodel.Entry{Detail: map[string]any{}}
	err := row.Scan(
		&e.ID, &e.At, database.Str(&e.UserID), &e.UserEmail, &e.Summary, &e.Outcome, &e.Error,
		&e.Action, &e.Method, &e.Path, &e.Target, &e.Status, &e.RemoteAddr,
		database.JSON(&e.Detail), database.Str(&e.ProjectID), &e.Project)
	if err != nil {
		return nil, err
	}

	return e, nil
}

// Put appends an entry. Its texts repeat what the request sent, so each is made storable: a NUL in a body would
// otherwise fail the insert and leave the action out of the trail.
func (s *Store) Put(ctx context.Context, e *auditmodel.Entry) error {
	if e.At.IsZero() {
		e.At = time.Now().UTC()
	}

	if e.Detail == nil {
		e.Detail = map[string]any{}
	}

	_, err := s.Exec(ctx, `
		INSERT INTO audit_log (id, at, user_id, user_email, summary, outcome, error, action, method, path, target,
			status, remote_addr, detail, project_id, project)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.ID, e.At, database.NullStr(e.UserID), text.Storable(e.UserEmail), text.Storable(e.Summary), e.Outcome,
		text.Storable(e.Error), text.Storable(e.Action), e.Method, text.Storable(e.Path), text.Storable(e.Target),
		e.Status, e.RemoteAddr, database.MustJSON(e.Detail), database.NullStr(e.ProjectID), text.Storable(e.Project))

	return err
}

// List pages entries, newest first.
func (s *Store) List(ctx context.Context, f store.AuditFilter, limit, offset int) ([]*auditmodel.Entry, int, error) {
	var w database.Where
	if f.UserID != "" {
		w.And(`user_id = ?`, f.UserID)
	}

	if f.Action != "" {
		w.And(`(summary ILIKE ? OR action ILIKE ?)`, database.Contains(f.Action), database.Contains(f.Action))
	}

	if f.Outcome != "" {
		w.And(`outcome = ?`, f.Outcome)
	}

	if f.Target != "" {
		w.And(`target = ?`, f.Target)
	}

	if f.ProjectID != "" {
		w.And(`project_id = ?`, f.ProjectID)
	}

	return database.Page(ctx, s.Reader(true), `SELECT COUNT(*) FROM audit_log`+w.String(),
		entrySelect+w.String()+` ORDER BY at DESC LIMIT ? OFFSET ?`, w.Args(), limit, offset, scanEntry)
}

// DeleteOlder removes entries before the cutoff.
func (s *Store) DeleteOlder(ctx context.Context, before time.Time) (int, error) {
	n, err := database.Affected(s.Exec(ctx, `DELETE FROM audit_log WHERE at < ?`, before))

	return int(n), err
}
