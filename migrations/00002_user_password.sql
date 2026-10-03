-- +goose Up
CREATE TABLE user_password (
  user_name text PRIMARY KEY,
  hash text NOT NULL
);
CREATE TABLE series (
  name text PRIMARY KEY,
  current bigint NOT NULL DEFAULT 0
);

-- +goose Down
DROP TABLE series;
DROP TABLE user_password;
