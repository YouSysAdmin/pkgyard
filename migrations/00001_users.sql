-- +goose Up
-- role is admin, who runs the platform and every project, or member,
-- who gets what the projects they belong to give. account_type is how the account signs in: local holds its
-- password and second factors here, oidc signs in at the identity
-- provider, which keeps both. totp_step is the last time step a code
-- was accepted for, so a code is good once. factor_failures and
-- factor_locked_until lock the second factor after wrong codes.
CREATE TABLE users (
    id                  UUID PRIMARY KEY,
    email               TEXT NOT NULL UNIQUE,
    password_hash       TEXT,
    role                TEXT NOT NULL DEFAULT 'member' CHECK (role IN ('admin', 'member')),
    disabled            BOOLEAN NOT NULL DEFAULT FALSE,
    account_type        TEXT NOT NULL DEFAULT 'local',
    totp_secret         TEXT,
    totp_enabled        BOOLEAN NOT NULL DEFAULT FALSE,
    totp_step           BIGINT NOT NULL DEFAULT 0,
    factor_failures     INTEGER NOT NULL DEFAULT 0,
    factor_locked_until TIMESTAMPTZ,
    created_at          TIMESTAMPTZ NOT NULL,
    last_login_at       TIMESTAMPTZ
);

-- +goose Down
DROP TABLE users;
