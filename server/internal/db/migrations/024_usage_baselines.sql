-- 024_usage_baselines.sql:
-- Claude Code (modelUsage, total_cost_usd) and Codex (tokenUsage.total) report usage as
-- running totals for the whole harness session, and those totals carry over when a session
-- is resumed. The server keeps the last cumulative snapshot per thread so each turn can
-- record only its own usage (cumulative − baseline).
CREATE TABLE IF NOT EXISTS harness_usage_baselines (
    thread_id  TEXT PRIMARY KEY REFERENCES threads(id) ON DELETE CASCADE,
    harness    TEXT NOT NULL,
    session_id TEXT NOT NULL,
    snapshot   JSONB NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
