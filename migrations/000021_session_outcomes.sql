BEGIN;

CREATE TABLE session_outcomes (
    session_id uuid NOT NULL REFERENCES play_sessions (id) ON DELETE CASCADE,
    reporter_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    outcome text NOT NULL CHECK (outcome IN ('played', 'partner_no_show', 'i_cancelled')),
    reported_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (session_id, reporter_id)
);

COMMIT;
