-- 153_agent_sessions.sql (TON-635): the session of each agent that has worked in a thread, and the last turn it holds. A thread
-- that goes back to an agent goes on in that one's own session, and is only told what happened since. thread_session_origins
-- keeps the newest one of the thread, as before: the previous binary reads and writes that.
CREATE TABLE IF NOT EXISTS agent_sessions (
    thread_id     TEXT NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
    harness       TEXT NOT NULL,
    session_id    TEXT NOT NULL DEFAULT '',
    target_id     TEXT NOT NULL DEFAULT '',
    cwd           TEXT NOT NULL DEFAULT '',
    config_dir    TEXT NOT NULL DEFAULT '',
    last_turn_id  TEXT NOT NULL DEFAULT '',
    usage         JSONB,                     -- what the session had used by then, which some agents report as a running total
    copy_key      TEXT NOT NULL DEFAULT '',  -- a sealed copy of its file, for a sandbox that is gone
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (thread_id, harness)
);
