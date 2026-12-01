-- +goose Up
-- Every write through the API: who, what, on which path, with what
-- outcome. Written after the handler answered, so the status is the
-- real one.
CREATE TABLE audit_log (
    id          UUID PRIMARY KEY,
    at          TIMESTAMPTZ NOT NULL,
    user_id     UUID,
    user_email  TEXT NOT NULL DEFAULT '',
    action      TEXT NOT NULL,
    method      TEXT NOT NULL,
    path        TEXT NOT NULL,
    target      TEXT NOT NULL DEFAULT '',
    status      INTEGER NOT NULL,
    remote_addr TEXT NOT NULL DEFAULT '',
    detail      JSONB NOT NULL DEFAULT '{}',
    -- The project the request was made in, no FK so a deleted project keeps
    -- its trail, project is the name at the time.
    project_id  UUID,
    project     TEXT NOT NULL DEFAULT '',
    -- summary is the entry as a person reads it, "changed node web-1:
    -- policy web". outcome is ok, refused, rejected or failed, error the
    -- server's reason when it was not ok.
    summary     TEXT NOT NULL DEFAULT '',
    outcome     TEXT NOT NULL DEFAULT '',
    error       TEXT NOT NULL DEFAULT ''
);

CREATE INDEX audit_log_at_idx ON audit_log (at DESC);
CREATE INDEX audit_log_user_id_at_idx ON audit_log (user_id, at DESC);
CREATE INDEX audit_log_project_id_at_idx ON audit_log (project_id, at DESC);

-- +goose Down
DROP TABLE audit_log;
