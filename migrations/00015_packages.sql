-- +goose Up
-- A package in a repository, of one format, where its dist and component put it. path is where it is served under
-- the format's directory and blob_hash, the sha256 of the file, what the blob store keeps it under. The same file may
-- sit in several dists at one path.
-- fields is what the format's index is built from, in the format's own shape.
CREATE TABLE packages (
    id          UUID PRIMARY KEY,
    repo_id     UUID NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
    format      TEXT NOT NULL,
    dist        TEXT NOT NULL DEFAULT '',
    component   TEXT NOT NULL DEFAULT '',
    name        TEXT NOT NULL,
    version     TEXT NOT NULL,
    arch        TEXT NOT NULL,
    path        TEXT NOT NULL,
    blob_hash   TEXT NOT NULL,
    size        BIGINT NOT NULL,
    md5         TEXT NOT NULL,
    sha1        TEXT NOT NULL,
    sha512      TEXT NOT NULL,
    summary     TEXT NOT NULL DEFAULT '',
    fields      JSONB NOT NULL DEFAULT '{}',
    uploaded_by UUID REFERENCES users(id) ON DELETE SET NULL,
    -- Who uploaded it as the request named them, an access token's label for an upload with one, kept when the
    -- account goes.
    uploaded_by_label TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL,
    UNIQUE (repo_id, format, dist, component, name, version, arch)
);

CREATE INDEX packages_repo_path_idx ON packages (repo_id, format, path);
CREATE INDEX packages_repo_name_idx ON packages (repo_id, name);
CREATE INDEX packages_blob_hash_idx ON packages (blob_hash);

-- +goose Down
DROP TABLE packages;
