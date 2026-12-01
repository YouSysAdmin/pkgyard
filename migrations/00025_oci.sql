-- +goose Up
-- An OCI repository's blobs, linked to it once pushed or mounted into it: a layer or a config is read through a
-- repository that holds it, never by its digest alone. digest is the sha256 in hex, the blob store's key.
CREATE TABLE oci_blobs (
    repo_id    UUID NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
    digest     TEXT NOT NULL,
    size       BIGINT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (repo_id, digest)
);

CREATE INDEX oci_blobs_digest_idx ON oci_blobs (digest);

-- A manifest of an image, the image being a path inside the repository, "" for the repository itself. Its bytes are
-- in the blob store under its digest. blobs are the config and layers it names, children the manifests an index
-- names, subject the manifest it refers to (a signature, an SBOM), platforms an index's, each os/arch(/variant).
CREATE TABLE oci_manifests (
    repo_id       UUID NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
    image         TEXT NOT NULL,
    digest        TEXT NOT NULL,
    media_type    TEXT NOT NULL,
    artifact_type TEXT NOT NULL DEFAULT '',
    size          BIGINT NOT NULL,
    subject       TEXT NOT NULL DEFAULT '',
    blobs         JSONB NOT NULL DEFAULT '[]',
    children      JSONB NOT NULL DEFAULT '[]',
    platforms     JSONB NOT NULL DEFAULT '[]',
    pushed_by     TEXT NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (repo_id, image, digest)
);

CREATE INDEX oci_manifests_digest_idx ON oci_manifests (digest);
CREATE INDEX oci_manifests_subject_idx ON oci_manifests (repo_id, image, subject) WHERE subject <> '';

-- A tag of an image, the manifest it points at now.
CREATE TABLE oci_tags (
    repo_id    UUID NOT NULL,
    image      TEXT NOT NULL,
    tag        TEXT NOT NULL,
    digest     TEXT NOT NULL,
    pushed_by  TEXT NOT NULL DEFAULT '',
    updated_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (repo_id, image, tag),
    FOREIGN KEY (repo_id, image, digest) REFERENCES oci_manifests (repo_id, image, digest) ON DELETE CASCADE
);

-- A blob upload in progress: the chunks sent so far, each a blob of its own in the order sent, so any server takes
-- the next one. Dropped a day after its last chunk.
CREATE TABLE oci_uploads (
    id         UUID PRIMARY KEY,
    repo_id    UUID NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
    chunks     JSONB NOT NULL DEFAULT '[]',
    size       BIGINT NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL
);

-- +goose Down
DROP TABLE oci_uploads;
DROP TABLE oci_tags;
DROP TABLE oci_manifests;
DROP TABLE oci_blobs;
