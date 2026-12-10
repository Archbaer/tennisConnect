BEGIN;

-- Per-match chat state machine: none -> requested -> active | declined (terminal).
ALTER TABLE matches
    ADD COLUMN chat_state text NOT NULL DEFAULT 'none'
        CHECK (chat_state IN ('none', 'requested', 'active', 'declined')),
    ADD COLUMN chat_requested_by uuid REFERENCES users (id),
    ADD COLUMN chat_requested_at timestamptz;

-- Blind relay: ciphertext envelopes only, deleted by recipient ack or 7-day purge.
CREATE TABLE chat_envelopes (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    match_id uuid NOT NULL REFERENCES matches (id) ON DELETE CASCADE,
    sender_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    recipient_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    seq bigint NOT NULL CHECK (seq >= 0),
    client_ts timestamptz NOT NULL,
    ciphertext bytea NOT NULL CHECK (octet_length(ciphertext) BETWEEN 1 AND 16384),
    nonce bytea NOT NULL CHECK (octet_length(nonce) = 12),
    frank_sig bytea NOT NULL CHECK (octet_length(frank_sig) = 64),
    ciphertext_hash bytea NOT NULL CHECK (octet_length(ciphertext_hash) = 32),
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (match_id, sender_id, seq)
);

CREATE INDEX chat_envelopes_recipient_idx ON chat_envelopes (recipient_id, created_at);

-- Franking receipts outlive envelopes (90 days) so a moderator can verify a
-- reported message's signature + ciphertext hash without the server ever
-- holding plaintext.
CREATE TABLE chat_franking (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    match_id uuid NOT NULL REFERENCES matches (id) ON DELETE CASCADE,
    sender_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    recipient_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    seq bigint NOT NULL CHECK (seq >= 0),
    client_ts timestamptz NOT NULL,
    ciphertext_hash bytea NOT NULL CHECK (octet_length(ciphertext_hash) = 32),
    frank_sig bytea NOT NULL CHECK (octet_length(frank_sig) = 64),
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (match_id, sender_id, seq)
);

COMMIT;
