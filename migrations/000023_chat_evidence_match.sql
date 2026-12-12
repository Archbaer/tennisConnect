BEGIN;

ALTER TABLE chat_evidence
    ADD COLUMN match_id uuid REFERENCES matches (id) ON DELETE CASCADE;

CREATE INDEX chat_evidence_match_idx ON chat_evidence (match_id);

COMMIT;
