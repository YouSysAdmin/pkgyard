-- +goose Up
-- What a mirror fetched from its upstream, by the path a client asked for. status is the upstream's, 200 with the
-- body in the blob store or 404 remembered for a moment. headers are the upstream's a client is answered with, as
-- its ETag and Repr-Digest, so a client checking them reads what the upstream sent. A file is fresh until
-- expires_at, an immutable one for good. last_access_at decides what goes first when the cache is cut down.
CREATE TABLE upstream_cache (
    repo_id        UUID NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
    format         TEXT NOT NULL,
    path           TEXT NOT NULL,
    status         INTEGER NOT NULL,
    blob_hash      TEXT NOT NULL DEFAULT '',
    size           BIGINT NOT NULL DEFAULT 0,
    headers        JSONB NOT NULL DEFAULT '{}',
    immutable      BOOLEAN NOT NULL DEFAULT false,
    fetched_at     TIMESTAMPTZ NOT NULL,
    expires_at     TIMESTAMPTZ NOT NULL,
    last_access_at TIMESTAMPTZ NOT NULL,
    -- Fetched ahead by a sync rule: kept whatever eviction says, until the rule is removed.
    pinned         BOOLEAN NOT NULL DEFAULT false,
    PRIMARY KEY (repo_id, format, path)
);

CREATE INDEX upstream_cache_access_idx ON upstream_cache (last_access_at);
CREATE INDEX upstream_cache_blob_idx ON upstream_cache (blob_hash);

-- +goose Down
DROP TABLE upstream_cache;
