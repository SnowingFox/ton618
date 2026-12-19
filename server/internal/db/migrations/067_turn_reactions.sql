-- 067_turn_reactions.sql (TON-232): durable, authorized reactions on transcript turns.
CREATE TABLE IF NOT EXISTS turn_reactions (
    turn_id    TEXT NOT NULL REFERENCES turns(id) ON DELETE CASCADE,
    thread_id  TEXT NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
    user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    emoji      TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (turn_id, user_id)
);
CREATE INDEX IF NOT EXISTS idx_turn_reactions_thread ON turn_reactions (thread_id, turn_id);
