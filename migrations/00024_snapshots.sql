-- +goose Up
-- A dist of a system repository frozen as a snapshot of another: its packages are copies of the source's when it was
-- made, the files shared, and nothing changes them after, no upload, no delete, no retention. Deleting the snapshot
-- deletes its packages with it.
CREATE TABLE snapshots (
    repo_id    UUID NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
    format     TEXT NOT NULL,
    dist       TEXT NOT NULL,
    source     TEXT NOT NULL,
    created_by TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (repo_id, format, dist)
);

-- +goose Down
DROP TABLE snapshots;
