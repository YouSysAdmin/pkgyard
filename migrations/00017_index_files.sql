-- +goose Up
-- The published index of each dist of a format, file by file, its path under the format's directory, in the blob
-- store. A dist's rows are replaced in one transaction, so a client reads the old index or the new one, never half of
-- each. A file the new index no longer has is kept with superseded_at for a while, so a client that read the old
-- repomd.xml still finds what it names.
CREATE TABLE index_files (
    repo_id      UUID NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
    format       TEXT NOT NULL,
    dist         TEXT NOT NULL,
    path         TEXT NOT NULL,
    blob_hash    TEXT NOT NULL,
    size         BIGINT NOT NULL,
    published_at TIMESTAMPTZ NOT NULL,
    superseded_at TIMESTAMPTZ,
    PRIMARY KEY (repo_id, format, path)
);

CREATE INDEX index_files_repo_dist_idx ON index_files (repo_id, format, dist);
CREATE INDEX index_files_blob_hash_idx ON index_files (blob_hash);

-- +goose Down
DROP TABLE index_files;
