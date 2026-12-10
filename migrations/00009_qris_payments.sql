-- Native QRIS & manual bank/e-wallet payment methods and course orders (DAK-style flow).
-- +goose Up
CREATE TABLE qris_payment_methods (
  id BIGSERIAL PRIMARY KEY,
  type TEXT NOT NULL DEFAULT 'qris',
  name TEXT NOT NULL,
  provider TEXT NOT NULL DEFAULT '',
  account_number TEXT NOT NULL DEFAULT '',
  account_name TEXT NOT NULL DEFAULT '',
  instructions TEXT NOT NULL DEFAULT '',
  qr_image_url TEXT NOT NULL DEFAULT '',
  logo_url TEXT NOT NULL DEFAULT '',
  is_active BOOLEAN NOT NULL DEFAULT TRUE,
  sort_order INT NOT NULL DEFAULT 0,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  deleted_at TIMESTAMPTZ
);

CREATE TABLE qris_course_orders (
  id BIGSERIAL PRIMARY KEY,
  order_id TEXT NOT NULL UNIQUE,
  member TEXT NOT NULL,
  course TEXT NOT NULL,
  payment_method_id BIGINT REFERENCES qris_payment_methods(id),
  base_amount BIGINT NOT NULL,
  unique_code INT NOT NULL,
  amount BIGINT NOT NULL,
  currency TEXT NOT NULL DEFAULT 'IDR',
  status TEXT NOT NULL DEFAULT 'pending',
  proof_url TEXT NOT NULL DEFAULT '',
  proof_uploaded_at TIMESTAMPTZ,
  verified_by TEXT NOT NULL DEFAULT '',
  verified_at TIMESTAMPTZ,
  admin_note TEXT NOT NULL DEFAULT '',
  merchant_reference TEXT NOT NULL DEFAULT '',
  paid_at TIMESTAMPTZ,
  expires_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_qris_course_orders_member_course ON qris_course_orders (member, course, status);
CREATE INDEX idx_qris_course_orders_unique_code ON qris_course_orders (unique_code, status);

-- +goose Down
DROP TABLE IF EXISTS qris_course_orders;
DROP TABLE IF EXISTS qris_payment_methods;
