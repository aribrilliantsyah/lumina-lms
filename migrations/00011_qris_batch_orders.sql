-- Extend QRIS checkout orders to support both LMS Course and LMS Batch.
-- +goose Up
ALTER TABLE qris_course_orders
  ADD COLUMN IF NOT EXISTS item_type TEXT NOT NULL DEFAULT 'course',
  ADD COLUMN IF NOT EXISTS batch TEXT NOT NULL DEFAULT '';

ALTER TABLE qris_course_orders
  ALTER COLUMN course SET DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_qris_orders_member_item
  ON qris_course_orders (member, item_type, course, batch, status);

-- +goose Down
DROP INDEX IF EXISTS idx_qris_orders_member_item;
ALTER TABLE qris_course_orders
  DROP COLUMN IF EXISTS batch,
  DROP COLUMN IF EXISTS item_type;
