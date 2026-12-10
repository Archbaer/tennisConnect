BEGIN;

-- Ratchet header message number (#55): sender-chain n at seal time.
-- envelope.seq is a global monotonic counter and diverges from n after
-- every DH ratchet step, so n must travel explicitly.
ALTER TABLE chat_envelopes ADD COLUMN header_n int;

COMMIT;
