-- Website origins allowed to call the API from a browser (CORS), per key.
-- +goose Up
ALTER TABLE api_keys ADD COLUMN allowed_origins text[] NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE api_keys DROP COLUMN allowed_origins;
