-- +goose Up
CREATE TABLE mail_outbox (
  id bigserial PRIMARY KEY,
  recipients text[] NOT NULL,
  cc text[] NOT NULL DEFAULT '{}',
  subject text NOT NULL,
  html text NOT NULL,
  reply_to text NOT NULL DEFAULT '',
  status text NOT NULL DEFAULT 'queued',
  error text NOT NULL DEFAULT '',
  attempts int NOT NULL DEFAULT 0,
  created_at timestamptz NOT NULL DEFAULT now(),
  sent_at timestamptz
);
CREATE INDEX mail_outbox_status ON mail_outbox(status);

-- +goose Down
DROP TABLE mail_outbox;
