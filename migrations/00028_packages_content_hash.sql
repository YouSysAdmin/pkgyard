-- +goose Up
-- The sha256 of what tells a package from another however it is signed: the file's for most formats, for rpm the
-- lead, the main header and the payload, which a signature made on upload leaves as they are. The same package sent
-- again is told by it, a signature made again never being the same bytes. Empty for a row stored before, worked out
-- from its file the first time it is needed.
ALTER TABLE packages ADD COLUMN content_hash TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE packages DROP COLUMN content_hash;
