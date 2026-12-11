-- 006_thread_btw.sql:
-- Persist /btw side questions and answers per thread so they survive navigation and reload.

CREATE TABLE IF NOT EXISTS thread_btw (
    id          TEXT PRIMARY KEY,
    thread_id   TEXT NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
    question    TEXT NOT NULL,
    answer      TEXT NOT NULL DEFAULT '',
    model       TEXT NOT NULL DEFAULT '',
    duration_ms BIGINT,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_thread_btw_thread_created
    ON thread_btw(thread_id, created_at ASC);
