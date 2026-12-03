BEGIN;

ALTER TABLE photos ADD COLUMN processing_at timestamptz;

COMMIT;
