-- +goose Up
CREATE TABLE sessions (
  sid text PRIMARY KEY,
  user_name text NOT NULL,
  csrf_token text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  last_seen timestamptz NOT NULL DEFAULT now(),
  expires_at timestamptz NOT NULL
);
CREATE INDEX sessions_user ON sessions(user_name);

-- +goose Down
DROP TABLE sessions;
