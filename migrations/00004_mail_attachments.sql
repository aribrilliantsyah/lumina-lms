-- +goose Up
ALTER TABLE mail_outbox ADD COLUMN attachments jsonb NOT NULL DEFAULT '[]';

-- +goose Down
ALTER TABLE mail_outbox DROP COLUMN attachments;
