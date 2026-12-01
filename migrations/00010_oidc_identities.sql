-- +goose Up
-- The identity provider's subject, linked to the account it signs in.
-- The subject survives an email change at the provider.
CREATE TABLE oidc_identities (
    issuer     TEXT NOT NULL,
    subject    TEXT NOT NULL,
    user_id    UUID NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    email      TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL,
    last_seen  TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (issuer, subject)
);

CREATE INDEX oidc_identities_user_idx ON oidc_identities (user_id);

-- +goose Down
DROP TABLE oidc_identities;
