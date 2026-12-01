-- +goose Up
-- A token that reads a project's repositories, or one of them, and with write uploads to them: what a machine's apt,
-- dnf, pacman or apk and a CI job hold. Only the hash of the secret is stored. expires_at NULL never expires.
CREATE TABLE access_tokens (
    id           UUID PRIMARY KEY,
    project_id   UUID NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    repo_id      UUID REFERENCES repos(id) ON DELETE CASCADE,
    name         TEXT NOT NULL,
    permission   TEXT NOT NULL CHECK (permission IN ('read', 'write', 'delete')),
    token_hash   TEXT NOT NULL UNIQUE,
    created_by   UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at   TIMESTAMPTZ NOT NULL,
    expires_at   TIMESTAMPTZ,
    last_used_at TIMESTAMPTZ,
    UNIQUE (project_id, name)
);

CREATE INDEX access_tokens_repo_idx ON access_tokens (repo_id);

-- +goose Down
DROP TABLE access_tokens;
