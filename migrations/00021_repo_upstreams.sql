-- +goose Up
-- The upstream a format of a repository mirrors: a request it has no file for is fetched from url, cached and served.
-- metadata_ttl is how long, in seconds, a file that changes upstream is served before it is asked for again. private
-- lists the names never asked of the upstream, an npm scope (@acme) standing for every name under it, so a name the
-- projects publish themselves is never taken from somebody who published it upstream.
CREATE TABLE repo_upstreams (
    repo_id      UUID NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
    format       TEXT NOT NULL,
    url          TEXT NOT NULL,
    metadata_ttl INTEGER NOT NULL,
    private      JSONB NOT NULL DEFAULT '[]',
    -- The proxy of outbound.proxies the upstream is reached through, by name, empty for none.
    proxy        TEXT NOT NULL DEFAULT '',
    -- What the upstream is signed in to with, an OCI registry's user and its password or token, sealed with
    -- crypto.encryption_key. Empty for none.
    username     TEXT NOT NULL DEFAULT '',
    password     TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (repo_id, format)
);

-- +goose Down
DROP TABLE repo_upstreams;
