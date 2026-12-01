-- +goose Up
-- The dist-tags of a package an npm format of a repository holds: latest, next and the like, each naming a version.
CREATE TABLE npm_dist_tags (
    repo_id    UUID NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
    name       TEXT NOT NULL,
    tag        TEXT NOT NULL,
    version    TEXT NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (repo_id, name, tag)
);

-- +goose Down
DROP TABLE npm_dist_tags;
