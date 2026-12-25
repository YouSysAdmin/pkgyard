package project

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/yousysadmin/pkgyard/internal/database"
	"github.com/yousysadmin/pkgyard/internal/domain/store"
	projectmodel "github.com/yousysadmin/pkgyard/internal/models/project"
)

// Store persists projects, roles and members.
type Store struct{ database.Base }

// NewStore binds the store to db.
func NewStore(db *sql.DB) *Store { return &Store{database.NewBase(db)} }

// ErrLastOwner refuses leaving a project without an owner.
var ErrLastOwner = errors.New("the project would be left without an owner")

const projectSelect = `
SELECT p.id, p.name, p.description, p.created_at
FROM projects p`

func scanProject(row database.Scanner) (*projectmodel.Project, error) {
	var p projectmodel.Project
	if err := row.Scan(&p.ID, &p.Name, &p.Description, &p.CreatedAt); err != nil {
		return nil, err
	}

	return &p, nil
}

func (s *Store) one(ctx context.Context, where string, arg any) (*projectmodel.Project, error) {
	return database.One(s.QueryRow(ctx, projectSelect+` WHERE `+where, arg), scanProject)
}

// Get fetches by id, (nil, nil) when missing.
func (s *Store) Get(ctx context.Context, id string) (*projectmodel.Project, error) {
	return s.one(ctx, `p.id = ?`, id)
}

// GetByName fetches by name, (nil, nil) when missing.
func (s *Store) GetByName(ctx context.Context, name string) (*projectmodel.Project, error) {
	return s.one(ctx, `p.name = ?`, name)
}

// List returns every project, or with userID the ones that user belongs to, by name.
func (s *Store) List(ctx context.Context, userID string) ([]*projectmodel.Project, error) {
	q, args := projectSelect+` ORDER BY p.name`, []any{}
	if userID != "" {
		q = projectSelect + `
		WHERE EXISTS (SELECT 1 FROM project_members m WHERE m.project_id = p.id AND m.user_id = ?)
		ORDER BY p.name`
		args = append(args, userID)
	}

	return database.List(ctx, s, scanProject, q, args...)
}

// Put upserts a project.
func (s *Store) Put(ctx context.Context, p *projectmodel.Project) error {
	if p.CreatedAt.IsZero() {
		p.CreatedAt = time.Now().UTC()
	}

	_, err := s.Exec(ctx, `
		INSERT INTO projects (id, name, description, created_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			name = excluded.name,
			description = excluded.description`,
		p.ID, p.Name, p.Description, p.CreatedAt)

	return err
}

// Update changes a project's name and description, nil for one that stays.
func (s *Store) Update(ctx context.Context, id string, name, description *string) error {
	_, err := s.Exec(ctx, `
		UPDATE projects
		SET name = COALESCE(?, name),
			description = COALESCE(?, description)
		WHERE id = ?`, name, description, id)

	return err
}

// Create adds a new project with its first roles in one transaction, a taken name a unique violation.
func (s *Store) Create(ctx context.Context, p *projectmodel.Project, roles ...*projectmodel.Role) error {
	if p.CreatedAt.IsZero() {
		p.CreatedAt = time.Now().UTC()
	}

	return s.InTx(ctx, func(tx *database.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO projects (id, name, description, created_at) VALUES (?, ?, ?, ?)`,
			p.ID, p.Name, p.Description, p.CreatedAt); err != nil {
			return err
		}

		for _, r := range roles {
			if r.CreatedAt.IsZero() {
				r.CreatedAt = p.CreatedAt
			}

			if _, err := tx.Exec(ctx, `
				INSERT INTO project_roles (id, project_id, name, description, permissions, created_at)
				VALUES (?, ?, ?, ?, ?, ?)`,
				r.ID, p.ID, r.Name, r.Description, database.MustJSON(r.Permissions), r.CreatedAt); err != nil {
				return err
			}
		}

		return nil
	})
}

// Delete removes a project with its roles, members and service accounts. A project that still owns anything
// is refused by the references to it.
func (s *Store) Delete(ctx context.Context, id string) error {
	return s.InTx(ctx, func(tx *database.Tx) error {
		for _, q := range []string{
			`
			DELETE FROM users
			WHERE id IN (
				SELECT user_id
				FROM service_accounts
				WHERE project_id = ?
			)`,
			`DELETE FROM project_members WHERE project_id = ?`,
			`DELETE FROM project_roles WHERE project_id = ?`,
			`DELETE FROM projects WHERE id = ?`,
		} {
			if _, err := tx.Exec(ctx, q, id); err != nil {
				return err
			}
		}

		return nil
	})
}

const roleSelect = `
SELECT
	r.id, r.project_id, r.name, r.description, r.permissions, r.created_at,
	(SELECT COUNT(*) FROM project_members m WHERE m.role_id = r.id)
FROM project_roles r`

func scanRole(row database.Scanner) (*projectmodel.Role, error) {
	r := &projectmodel.Role{Permissions: []string{}}
	if err := row.Scan(&r.ID, &r.ProjectID, &r.Name, &r.Description, database.JSON(&r.Permissions), &r.CreatedAt,
		&r.Members); err != nil {
		return nil, err
	}

	return r, nil
}

// Roles lists a project's roles by name.
func (s *Store) Roles(ctx context.Context, projectID string) ([]*projectmodel.Role, error) {
	return database.List(ctx, s, scanRole, roleSelect+` WHERE r.project_id = ? ORDER BY r.name`, projectID)
}

// Role fetches one of a project's roles, (nil, nil) when missing or another project's.
func (s *Store) Role(ctx context.Context, projectID, id string) (*projectmodel.Role, error) {
	return database.One(s.QueryRow(ctx, roleSelect+`
		WHERE r.project_id = ?
			AND r.id = ?`,
		projectID, id), scanRole)
}

// PutRole upserts a role.
func (s *Store) PutRole(ctx context.Context, r *projectmodel.Role) error {
	if r.CreatedAt.IsZero() {
		r.CreatedAt = time.Now().UTC()
	}

	_, err := s.Exec(ctx, `
		INSERT INTO project_roles (id, project_id, name, description, permissions, created_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			name = excluded.name,
			description = excluded.description,
			permissions = excluded.permissions`,
		r.ID, r.ProjectID, r.Name, r.Description, database.MustJSON(r.Permissions), r.CreatedAt)

	return err
}

// UpdateRole writes what ch changes of a role while its permissions are still those of r, which the caller was held
// to: a role widened, narrowed or deleted since is left alone.
func (s *Store) UpdateRole(ctx context.Context, r *projectmodel.Role, ch store.RoleChange) (bool, error) {
	var permissions any
	if ch.Permissions != nil {
		permissions = database.MustJSON(*ch.Permissions)
	}

	n, err := database.Affected(s.Exec(ctx, `
		UPDATE project_roles
		SET name = COALESCE(?, name),
			description = COALESCE(?, description),
			permissions = COALESCE(?, permissions)
		WHERE project_id = ?
			AND id = ?
			AND permissions = ?`,
		ch.Name, ch.Description, permissions, r.ProjectID, r.ID, database.MustJSON(r.Permissions)))

	return n == 1, err
}

// DeleteRole removes a role no member holds, the reference refuses one that is held.
func (s *Store) DeleteRole(ctx context.Context, projectID, id string) (bool, error) {
	n, err := database.Affected(s.Exec(ctx, `DELETE FROM project_roles WHERE project_id = ? AND id = ?`, projectID, id))

	return n == 1, err
}

const memberSelect = `
SELECT m.project_id, m.user_id, u.email, COALESCE(m.role_id::text, ''), COALESCE(r.name, ''), m.owner, m.created_at
FROM project_members m
JOIN users u ON u.id = m.user_id
LEFT JOIN project_roles r ON r.id = m.role_id`

func scanMember(row database.Scanner) (*projectmodel.Member, error) {
	var m projectmodel.Member
	if err := row.Scan(&m.ProjectID, &m.UserID, &m.Email, &m.RoleID, &m.RoleName, &m.Owner, &m.CreatedAt); err != nil {
		return nil, err
	}

	return &m, nil
}

// Members lists a project's members by email, people only: its service accounts are listed on their own.
func (s *Store) Members(ctx context.Context, projectID string) ([]*projectmodel.Member, error) {
	return database.List(ctx, s, scanMember, memberSelect+`
		WHERE m.project_id = ?
			AND u.account_type <> 'service'
		ORDER BY u.email`,
		projectID)
}

// Member fetches one membership, (nil, nil) when the user is not in the project.
func (s *Store) Member(ctx context.Context, projectID, userID string) (*projectmodel.Member, error) {
	return database.One(s.QueryRow(ctx, memberSelect+`
		WHERE m.project_id = ?
			AND m.user_id = ?`,
		projectID, userID), scanMember)
}

// lockOwners holds a project's owners as they are until tx ends. Two owners stepping down together each change a row
// of their own and would each still see the other as an owner, so whoever takes an owner away locks the project first.
func lockOwners(ctx context.Context, tx *database.Tx, projectID string) error {
	_, err := tx.Exec(ctx, `SELECT 1 FROM projects WHERE id = ? FOR NO KEY UPDATE`, projectID)

	return err
}

// PutMember adds or changes a membership. Taking ownership away from the last owner is refused.
func (s *Store) PutMember(ctx context.Context, m *projectmodel.Member) error {
	if m.CreatedAt.IsZero() {
		m.CreatedAt = time.Now().UTC()
	}

	return s.InTx(ctx, func(tx *database.Tx) error {
		if err := lockOwners(ctx, tx, m.ProjectID); err != nil {
			return err
		}

		n, err := database.Affected(tx.Exec(ctx, `
			INSERT INTO project_members (project_id, user_id, role_id, owner, created_at)
			VALUES (?, ?, ?, ?, ?)
			ON CONFLICT (project_id, user_id) DO UPDATE SET
				role_id = excluded.role_id,
				owner = excluded.owner
			WHERE excluded.owner
				OR NOT project_members.owner
				OR EXISTS (
					SELECT 1
					FROM project_members o
					WHERE o.project_id = excluded.project_id
						AND o.owner
						AND o.user_id <> excluded.user_id
				)`,
			m.ProjectID, m.UserID, database.NullStr(m.RoleID), m.Owner, m.CreatedAt))
		if err == nil && n == 0 {
			return ErrLastOwner
		}

		return err
	})
}

// DeleteMember removes a membership, never the last owner's.
func (s *Store) DeleteMember(ctx context.Context, projectID, userID string) (bool, error) {
	m, err := s.Member(ctx, projectID, userID)
	if err != nil || m == nil {
		return false, err
	}

	err = s.InTx(ctx, func(tx *database.Tx) error {
		if err := lockOwners(ctx, tx, projectID); err != nil {
			return err
		}

		n, err := database.Affected(tx.Exec(ctx, `
			DELETE FROM project_members
			WHERE project_id = ?
				AND user_id = ?
				AND (NOT owner OR EXISTS (
					SELECT 1 FROM project_members o WHERE o.project_id = ? AND o.owner AND o.user_id <> ?))`,
			projectID, userID, projectID, userID))
		if err == nil && n == 0 {
			return ErrLastOwner
		}

		return err
	})

	return err == nil, err
}

// Access is what userID may do in each project it belongs to: the owner bit, or the role's permissions.
func (s *Store) Access(ctx context.Context, userID string) ([]projectmodel.Access, error) {
	return database.List(ctx, s, func(row database.Scanner) (projectmodel.Access, error) {
		a := projectmodel.Access{Permissions: []string{}}
		err := row.Scan(&a.ProjectID, &a.Name, &a.Owner, database.JSON(&a.Permissions))

		return a, err
	}, `
		SELECT p.id, p.name, m.owner, COALESCE(r.permissions, '[]')
		FROM project_members m
		JOIN projects p ON p.id = m.project_id
		LEFT JOIN project_roles r ON r.id = m.role_id
		WHERE m.user_id = ?
		ORDER BY p.name`,
		userID)
}
