-- +goose Up
-- A WebAuthn challenge is answerable once, on any server: the first
-- finish inserts it, a replay meets the primary key.
CREATE TABLE passkey_challenges (
    challenge  TEXT PRIMARY KEY,
    expires_at TIMESTAMPTZ NOT NULL
);

-- +goose Down
DROP TABLE passkey_challenges;
