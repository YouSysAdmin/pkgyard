-- +goose Up
-- A role is a list of "resource:action" permissions, or "*", that a
-- project writes for itself.
CREATE TABLE project_roles (
    id          UUID PRIMARY KEY,
    project_id  UUID NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    name        TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    permissions JSONB NOT NULL DEFAULT '[]',
    created_at  TIMESTAMPTZ NOT NULL,
    UNIQUE (project_id, name)
);

-- +goose Down
DROP TABLE project_roles;
