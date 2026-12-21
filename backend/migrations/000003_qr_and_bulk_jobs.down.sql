-- 000003_qr_and_bulk_jobs.down.sql

ALTER TABLE click_events
    DROP COLUMN IF EXISTS channel;

DROP TABLE IF EXISTS bulk_upload_jobs;
DROP TABLE IF EXISTS qr_codes;
