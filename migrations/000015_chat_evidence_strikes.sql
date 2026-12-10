BEGIN;

-- Chat abuse reports require screenshot evidence; proven reports can be
-- upheld (strike) without an immediate ban.
ALTER TABLE reports DROP CONSTRAINT reports_category_check;
ALTER TABLE reports ADD CHECK (category IN (
    'fake_profile',
    'inappropriate_photos',
    'harassment',
    'contact_details',
    'underage',
    'other',
    'chat_abuse'
));

ALTER TABLE reports DROP CONSTRAINT reports_status_check;
ALTER TABLE reports ADD CHECK (status IN ('open', 'upheld', 'dismissed', 'banned'));

CREATE TABLE chat_evidence (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    uploader_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    object_key text NOT NULL UNIQUE CHECK (char_length(object_key) BETWEEN 1 AND 128),
    used_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now()
);

ALTER TABLE reports ADD COLUMN evidence_key text;

ALTER TABLE users ADD COLUMN watchlisted_at timestamptz;

-- Identity fingerprints of deleted accounts stay revoked even if the same
-- person returns with a fresh identity on a new account.
ALTER TABLE users DROP CONSTRAINT users_ban_category_check;
ALTER TABLE users ADD CHECK (ban_category IS NULL OR ban_category IN (
    'fake_profile', 'inappropriate_photos', 'harassment',
    'contact_details', 'underage', 'other', 'chat_abuse'
));

ALTER TABLE report_events DROP CONSTRAINT report_events_action_check;
ALTER TABLE report_events ADD CHECK (action IN (
    'submitted', 'dismissed', 'banned', 'appeal_submitted',
    'upheld_strike1', 'banned_strike2'
));

CREATE TABLE revoked_identity_fingerprints (
    fingerprint text PRIMARY KEY CHECK (char_length(fingerprint) = 64),
    revoked_at timestamptz NOT NULL DEFAULT now()
);

COMMIT;
