BEGIN;

-- Opt-in E2E chat: identity material split. The server stores only public
-- keys and fingerprints; private keys never leave the user's device.
ALTER TABLE profiles
    ADD COLUMN chat_enabled boolean NOT NULL DEFAULT false;

CREATE TABLE identity_keys (
    user_id uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    encryption_public_key text NOT NULL CHECK (char_length(encryption_public_key) BETWEEN 40 AND 48),
    signing_public_key text NOT NULL CHECK (char_length(signing_public_key) BETWEEN 40 AND 48),
    fingerprint text NOT NULL UNIQUE CHECK (char_length(fingerprint) = 64),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- Server-side copy of the identity key wrapped under a user-held recovery
-- code (ciphertext only; the code itself never reaches the server).
CREATE TABLE chat_recovery (
    user_id uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    wrapped_key bytea NOT NULL CHECK (octet_length(wrapped_key) BETWEEN 16 AND 4096),
    salt bytea NOT NULL CHECK (octet_length(salt) = 16),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE chat_consents (
    user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    version text NOT NULL CHECK (char_length(version) BETWEEN 1 AND 32),
    agreed_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, version)
);

COMMIT;
