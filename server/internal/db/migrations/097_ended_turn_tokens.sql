-- 097_ended_turn_tokens.sql (TON-388): sha256 of the tokens of turns that ended, kept for a day, so a
-- command an agent left running learns that its turn is over instead of "invalid or unknown token".
-- A row never lets anybody in. New table only; older binaries never read it.
CREATE TABLE IF NOT EXISTS ended_turn_tokens (
    token_hash TEXT PRIMARY KEY,
    ended_at   TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_ended_turn_tokens_ended_at ON ended_turn_tokens (ended_at);
