-- +goose Up
-- What a mirror of an OS repository keeps fresh ahead of any machine: its targets, each in its format's words
-- (bookworm/main/amd64, 9/BaseOS/x86_64/os, core/x86_64, v3.20/main/x86_64), their signed index and what a client
-- reads of it fetched every every_seconds. A server claims a refresh due at next_run_at until claimed_until.
CREATE TABLE mirror_refreshes (
    repo_id       UUID PRIMARY KEY REFERENCES repos(id) ON DELETE CASCADE,
    targets       JSONB NOT NULL DEFAULT '[]',
    every_seconds INTEGER NOT NULL,
    next_run_at   TIMESTAMPTZ NOT NULL,
    claimed_until TIMESTAMPTZ,
    last_run_at   TIMESTAMPTZ,
    last_error    TEXT NOT NULL DEFAULT '',
    last_fetched  INTEGER NOT NULL DEFAULT 0,
    updated_at    TIMESTAMPTZ NOT NULL
);

CREATE INDEX mirror_refreshes_due_idx ON mirror_refreshes (next_run_at);

-- +goose Down
DROP TABLE mirror_refreshes;
