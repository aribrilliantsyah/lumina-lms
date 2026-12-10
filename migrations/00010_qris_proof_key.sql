-- Track S3 object key for QRIS payment proofs.
-- +goose Up
ALTER TABLE qris_course_orders
  ADD COLUMN IF NOT EXISTS proof_s3_key TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE qris_course_orders
  DROP COLUMN IF EXISTS proof_s3_key;
