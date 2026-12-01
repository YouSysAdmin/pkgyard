// Package project is what a team owns, its roles and who belongs to it.
package project

import "time"

// Project owns repositories, signing keys and access tokens.
type Project struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	CreatedAt   time.Time `json:"created_at"`
}

// Role is a set of permissions a project writes for itself.
type Role struct {
	ID          string    `json:"id"`
	ProjectID   string    `json:"project_id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Permissions []string  `json:"permissions"`
	CreatedAt   time.Time `json:"created_at"`

	// Members is how many hold the role, read with the row.
	Members int `json:"members"`
}

// Member is a user in a project. Owner holds every permission and may delete members' ownership,
// the role is ignored then. Email and RoleName come from the join.
type Member struct {
	ProjectID string    `json:"project_id"`
	UserID    string    `json:"user_id"`
	Email     string    `json:"email"`
	RoleID    string    `json:"role_id,omitempty"`
	RoleName  string    `json:"role_name,omitempty"`
	Owner     bool      `json:"owner"`
	CreatedAt time.Time `json:"created_at"`
}

// Access is what a user may do in one project, for the console.
type Access struct {
	ProjectID   string   `json:"project_id"`
	Name        string   `json:"name"`
	Owner       bool     `json:"owner"`
	Permissions []string `json:"permissions"`
}
