-- API keys for the external participant API, and a log of every call made
-- against it. Keys are stored as a SHA-256 hash only; the plain key is shown
-- once when it is created.
-- +goose Up
CREATE TABLE api_keys (
  id bigserial PRIMARY KEY,
  name text NOT NULL,
  prefix text NOT NULL UNIQUE,          -- first characters, shown to identify a key
  key_hash text NOT NULL UNIQUE,        -- sha256 of the full key
  scopes text[] NOT NULL DEFAULT '{}',  -- participants:read, participants:write, enrollments:write
  allowed_ips text[] NOT NULL DEFAULT '{}', -- empty = any; entries are IPs or CIDRs
  rate_limit int NOT NULL DEFAULT 60,   -- requests per minute
  expires_at timestamptz,
  revoked_at timestamptz,
  revoked_reason text NOT NULL DEFAULT '',
  last_used_at timestamptz,
  last_used_ip text NOT NULL DEFAULT '',
  created_by text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE api_request_log (
  id bigserial PRIMARY KEY,
  at timestamptz NOT NULL DEFAULT now(),
  key_id bigint REFERENCES api_keys(id) ON DELETE SET NULL,
  key_prefix text NOT NULL DEFAULT '',  -- what the caller presented (never the full key)
  method text NOT NULL,
  path text NOT NULL,
  status int NOT NULL,
  outcome text NOT NULL,                -- ok, invalid_key, revoked, expired, ip_denied, scope_denied, rate_limited, error
  ip text NOT NULL DEFAULT '',
  user_agent text NOT NULL DEFAULT '',
  duration_ms int NOT NULL DEFAULT 0,
  error text NOT NULL DEFAULT ''
);
CREATE INDEX api_request_log_at ON api_request_log(at DESC);
CREATE INDEX api_request_log_key ON api_request_log(key_id, at DESC);
CREATE INDEX api_request_log_outcome ON api_request_log(outcome, at DESC);
CREATE INDEX api_request_log_ip ON api_request_log(ip, at DESC);

-- +goose Down
DROP TABLE api_request_log;
DROP TABLE api_keys;
