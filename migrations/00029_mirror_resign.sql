-- +goose Up
-- An OS mirror that signs the upstream's indexes again with the repository's own key, once they are checked against
-- the keys the upstream signs with, kept armored in upstream_key. Machines then trust the mirror's key alone.
ALTER TABLE repo_upstreams ADD COLUMN upstream_key TEXT NOT NULL DEFAULT '';
ALTER TABLE repo_upstreams ADD COLUMN resign BOOLEAN NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE repo_upstreams DROP COLUMN resign;
ALTER TABLE repo_upstreams DROP COLUMN upstream_key;
