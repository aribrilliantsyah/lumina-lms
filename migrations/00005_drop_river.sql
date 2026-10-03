-- River (Postgres job queue) was migrated in early builds but never used:
-- background work runs in-process (internal/jobs, platform.GoEnqueuer) and
-- mail is durable in mail_outbox. Drop its tables.
-- +goose Up
DROP TABLE IF EXISTS river_job, river_leader, river_queue, river_client_queue, river_client, river_notification, river_migration CASCADE;
DROP FUNCTION IF EXISTS river_job_notify() CASCADE;
DROP FUNCTION IF EXISTS river_job_state_in_bitmask(bit, river_job_state) CASCADE;
DROP TYPE IF EXISTS river_job_state CASCADE;

-- +goose Down
SELECT 1;
