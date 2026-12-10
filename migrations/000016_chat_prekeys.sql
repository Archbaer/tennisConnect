BEGIN;

-- X3DH prekey bundles (#52): public keys only, exactly like identity_keys.
CREATE TABLE chat_signed_prekeys (
    user_id uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    public_key text NOT NULL CHECK (char_length(public_key) BETWEEN 40 AND 48),
    signature text NOT NULL CHECK (char_length(signature) BETWEEN 80 AND 96),
    key_id bigint NOT NULL DEFAULT 1,
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE chat_one_time_prekeys (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    public_key text NOT NULL CHECK (char_length(public_key) BETWEEN 40 AND 48),
    consumed_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX chat_one_time_prekeys_user_idx
    ON chat_one_time_prekeys (user_id, consumed_at, id);

-- Ratchet headers on envelopes (nullable during rollout from v1).
ALTER TABLE chat_envelopes
    ADD COLUMN header_dh_pub text,
    ADD COLUMN header_pn int,
    ADD COLUMN header_opk_id bigint,
    ADD COLUMN eph_pub text;

COMMIT;
