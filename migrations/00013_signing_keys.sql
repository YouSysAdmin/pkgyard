-- +goose Up
-- An OpenPGP key a project signs its repositories' indexes with. private_key is the armored secret sealed with
-- crypto.encryption_key, it never leaves the server. A key a repository signs with is not deleted.
CREATE TABLE signing_keys (
    id          UUID PRIMARY KEY,
    project_id  UUID NOT NULL REFERENCES projects(id),
    name        TEXT NOT NULL,
    algorithm   TEXT NOT NULL,
    fingerprint TEXT NOT NULL,
    identity    TEXT NOT NULL,
    public_key  TEXT NOT NULL,
    private_key TEXT NOT NULL,
    created_by  UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at  TIMESTAMPTZ NOT NULL,
    UNIQUE (project_id, name)
);

-- +goose Down
DROP TABLE signing_keys;
