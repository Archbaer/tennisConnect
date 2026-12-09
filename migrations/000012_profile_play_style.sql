BEGIN;

ALTER TABLE profiles
    ADD COLUMN competitiveness text CHECK (competitiveness IN ('social', 'competitive')),
    ADD COLUMN format text CHECK (format IN ('singles', 'doubles', 'both'));

COMMIT;
