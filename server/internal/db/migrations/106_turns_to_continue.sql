-- 106_turns_to_continue.sql (TON-374): turns that a planned stop of the server cut, whose agent has ended for
-- sure and whose thread goes on by itself. The server that stops writes the row together with the turn's end.
-- It is gone once the thread went on, somebody pressed Stop, or it can't go on. New table only.
CREATE TABLE IF NOT EXISTS turns_to_continue (
    turn_id   TEXT PRIMARY KEY REFERENCES turns(id) ON DELETE CASCADE,
    thread_id TEXT NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
    user_id   TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE, -- who the turn acted as
    target_id TEXT NOT NULL,                                        -- where it ran
    until     TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_turns_to_continue_thread ON turns_to_continue (thread_id);
