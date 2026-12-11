BEGIN;

CREATE TABLE play_sessions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    match_id uuid NOT NULL REFERENCES matches (id) ON DELETE CASCADE,
    proposer_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    starts_at timestamptz NOT NULL,
    status text NOT NULL DEFAULT 'proposed'
        CHECK (status IN ('proposed', 'accepted', 'declined', 'cancelled')),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX play_sessions_live_unique
    ON play_sessions (match_id, starts_at)
    WHERE status IN ('proposed', 'accepted');

CREATE INDEX play_sessions_match_idx ON play_sessions (match_id, starts_at);

COMMIT;
