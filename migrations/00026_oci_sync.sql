-- +goose Up
-- What an OCI mirror fetches ahead of any pull, on a schedule: an image of the upstream, a tag or a glob of tags with
-- how many of the newest matching it are kept, and the platforms of a multi-architecture one ("all" for every one).
-- A server claims a rule due at next_run_at until claimed_until, so every server shares the work.
CREATE TABLE oci_sync_rules (
    id            UUID PRIMARY KEY,
    repo_id       UUID NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
    image         TEXT NOT NULL,
    tags          TEXT NOT NULL,
    keep          INTEGER NOT NULL,
    platforms     JSONB NOT NULL DEFAULT '[]',
    every_seconds INTEGER NOT NULL,
    next_run_at   TIMESTAMPTZ NOT NULL,
    claimed_until TIMESTAMPTZ,
    last_run_at   TIMESTAMPTZ,
    last_error    TEXT NOT NULL DEFAULT '',
    last_fetched  JSONB NOT NULL DEFAULT '[]',
    created_by    TEXT NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL,
    UNIQUE (repo_id, image, tags)
);

CREATE INDEX oci_sync_rules_due_idx ON oci_sync_rules (next_run_at);

-- +goose Down
DROP TABLE oci_sync_rules;
