-- +goose Up
-- A service account is a users row of account_type 'service' with no password or second factor, so every
-- reference to an account (created_by, the audit trail, the rate limiter) takes it as it is. This row ties it to its
-- one project, whose project_members row holds its role. The project reference has no cascade: deleting a project
-- deletes these accounts' users rows first, which takes this row, the membership and the tokens along.
CREATE TABLE service_accounts (
    user_id     UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    project_id  UUID NOT NULL REFERENCES projects(id),
    name        TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    created_by  UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at  TIMESTAMPTZ NOT NULL,
    UNIQUE (project_id, name)
);

-- +goose Down
DROP TABLE service_accounts;
