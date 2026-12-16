-- 051_thread_reads.sql (TON-170): per-person "Mark as unread".
--
-- One row per (thread, user) once that person has marked a thread unread. Opening the thread
-- clears the flag. Read state is personal: it never changes what other people see, and a
-- thread with no row counts as read (no backfill, no "everything is unread" on upgrade).
CREATE TABLE IF NOT EXISTS thread_reads (
    thread_id     TEXT NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
    user_id       TEXT NOT NULL,
    marked_unread BOOLEAN NOT NULL DEFAULT FALSE,
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (thread_id, user_id)
);

CREATE INDEX IF NOT EXISTS thread_reads_user_unread_idx
    ON thread_reads (user_id) WHERE marked_unread;
