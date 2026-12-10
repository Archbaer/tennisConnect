BEGIN;

-- Durable email blocklist (#64): copies of the lookup HMAC survive the
-- 30-day user purge so a banned address can never re-register.
CREATE TABLE blocked_emails (
    email_lookup_hmac bytea PRIMARY KEY CHECK (octet_length(email_lookup_hmac) = 32),
    blocked_at timestamptz NOT NULL DEFAULT now()
);

-- Backfill from currently banned/deleted accounts.
INSERT INTO blocked_emails (email_lookup_hmac)
SELECT email_lookup_hmac FROM users
WHERE banned_at IS NOT NULL OR deleted_at IS NOT NULL
ON CONFLICT (email_lookup_hmac) DO NOTHING;

COMMIT;
