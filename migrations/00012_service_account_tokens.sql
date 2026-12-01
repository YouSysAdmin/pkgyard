-- +goose Up
-- A bearer token of a service account, stored as the hash of its secret. Every token expires, a revoked one is
-- deleted.
CREATE TABLE service_account_tokens (
    id           UUID PRIMARY KEY,
    account_id   UUID NOT NULL REFERENCES service_accounts(user_id) ON DELETE CASCADE,
    name         TEXT NOT NULL,
    token_hash   TEXT NOT NULL UNIQUE,
    created_by   UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at   TIMESTAMPTZ NOT NULL,
    expires_at   TIMESTAMPTZ NOT NULL,
    last_used_at TIMESTAMPTZ
);

CREATE INDEX service_account_tokens_account_idx ON service_account_tokens (account_id);

-- +goose Down
DROP TABLE service_account_tokens;
