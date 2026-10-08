-- One-time nonces of dak.co.id SSO tokens (spec §3.1 rule 6), kept until exp + 60s.
-- +goose Up
CREATE TABLE dak_sso_nonces (
  nonce text PRIMARY KEY,
  expires_at timestamptz NOT NULL
);

-- +goose Down
DROP TABLE dak_sso_nonces;
