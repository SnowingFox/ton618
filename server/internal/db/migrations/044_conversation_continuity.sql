-- 044_conversation_continuity.sql (TON-141): faithful conversation carry-over.
-- thread_context_summaries: one stored compaction of a thread's earliest turns (1..through_turn_index),
-- written when a carry-over into a new native session doesn't fit the model's budget, and reused
-- (extended incrementally) by later carry-overs. through_turn_id detects a rewind past it.
CREATE TABLE IF NOT EXISTS thread_context_summaries (
    thread_id          TEXT PRIMARY KEY REFERENCES threads(id) ON DELETE CASCADE,
    through_turn_index INTEGER NOT NULL,
    through_turn_id    TEXT NOT NULL,
    summary            TEXT NOT NULL,
    model              TEXT NOT NULL DEFAULT '',
    source_tokens      INTEGER NOT NULL DEFAULT 0,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- thread_session_origins: where the thread's latest native harness session file lives (target,
-- cwd, config dir) and the last turn it holds, so switching the thread to another machine on the
-- same harness can move that file and resume natively instead of starting over.
CREATE TABLE IF NOT EXISTS thread_session_origins (
    thread_id    TEXT PRIMARY KEY REFERENCES threads(id) ON DELETE CASCADE,
    harness      TEXT NOT NULL,
    session_id   TEXT NOT NULL,
    target_id    TEXT NOT NULL,
    cwd          TEXT NOT NULL DEFAULT '',
    config_dir   TEXT NOT NULL DEFAULT '',
    last_turn_id TEXT NOT NULL DEFAULT '',
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
