-- +goose Up
-- A repository in one project. Its type is what it serves, set when it is made: system packages of every OS format
-- (apt, rpm, pacman, apk), each under its own path, or an npm registry, or a RubyGems source, served at its root.
-- Its name is its path under /r/<project>/, so it is unique in the project. A project with repositories is not
-- deleted: the reference has no cascade.
CREATE TABLE repos (
    id            UUID PRIMARY KEY,
    project_id    UUID NOT NULL REFERENCES projects(id),
    name          TEXT NOT NULL,
    type          TEXT NOT NULL DEFAULT 'system' CHECK (type IN ('system', 'npm', 'gem', 'pypi', 'oci')),
    visibility    TEXT NOT NULL CHECK (visibility IN ('public', 'private')),
    description   TEXT NOT NULL DEFAULT '',
    -- How many versions of a package and architecture a dist keeps, 0 for all. An OCI repository's tags per image.
    keep_versions INTEGER NOT NULL DEFAULT 0,
    -- The tags of an OCI repository its retention never drops, globs.
    protected_tags JSONB NOT NULL DEFAULT '["latest"]',
    -- The architectures every dist has an index for, a JSON list of Debian's words, each format names them its way.
    -- Empty for amd64 and arm64.
    architectures JSONB NOT NULL DEFAULT '[]',
    -- Whether a directory of the repository answers a browser with a listing of what it holds.
    browse        BOOLEAN NOT NULL DEFAULT false,
    -- The key the indexes are signed with, the project's own. A system repository's alone.
    signing_key_id UUID REFERENCES signing_keys(id),
    -- Whether an uploaded package is signed with that key: never, when it comes unsigned, or always in place of
    -- the signature it came with. For the formats whose packages are signed: rpm in the file, pacman beside it.
    sign_packages TEXT NOT NULL DEFAULT 'all' CHECK (sign_packages IN ('off', 'unsigned', 'all')),
    created_by    UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at    TIMESTAMPTZ NOT NULL,
    UNIQUE (project_id, name)
);

-- +goose Down
DROP TABLE repos;
