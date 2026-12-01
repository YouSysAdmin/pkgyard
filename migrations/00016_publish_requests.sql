-- +goose Up
-- A dist of one format whose index is to be built again, after a package came or went. requested_at moves with every change, the
-- publisher builds a dist once it has been still for a moment and takes the row only when it has not moved since.
CREATE TABLE publish_requests (
    repo_id      UUID NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
    format       TEXT NOT NULL,
    dist         TEXT NOT NULL,
    requested_at TIMESTAMPTZ NOT NULL,
    attempts     INTEGER NOT NULL DEFAULT 0,
    last_error   TEXT NOT NULL DEFAULT '',
    -- A publisher holds the request until then, after a failure the next try waits until then too.
    claimed_until TIMESTAMPTZ,
    PRIMARY KEY (repo_id, format, dist)
);

-- +goose Down
DROP TABLE publish_requests;
