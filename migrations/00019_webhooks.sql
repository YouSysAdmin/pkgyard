-- +goose Up
-- An endpoint a project's events are posted to. The secret signs every delivery, sealed with crypto.encryption_key.
-- events lists the event types sent, empty for every one, repo_id narrows them to one repository's.
CREATE TABLE webhooks (
    id         UUID PRIMARY KEY,
    project_id UUID NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    repo_id    UUID REFERENCES repos(id) ON DELETE CASCADE,
    name       TEXT NOT NULL,
    url        TEXT NOT NULL,
    secret     TEXT NOT NULL,
    events     JSONB NOT NULL DEFAULT '[]',
    active     BOOLEAN NOT NULL DEFAULT true,
    -- The proxy of outbound.proxies deliveries go through, by name, empty for none.
    proxy      TEXT NOT NULL DEFAULT '',
    created_by UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL,
    UNIQUE (project_id, name)
);

-- +goose Down
DROP TABLE webhooks;
