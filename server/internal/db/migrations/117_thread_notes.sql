-- 117_thread_notes.sql (TON-471): messages that a thread reads with its next turn.
--
-- due_at set: a routine message to an idle captain. It waits for others until then, and starts a turn when
-- nothing else has. due_at NULL: `ton threads tell --no-reply`, which never starts a turn.
-- A turn that starts claims what waits (turn_id), and has read it once it is in the agent's prompt (read_at).
-- A claim of a turn that no longer runs counts as none, so a crash gives the message back. Read rows stay for 90
-- days: they lead a captain's chat to what became of its message.

CREATE TABLE IF NOT EXISTS thread_notes (
    id           TEXT PRIMARY KEY,
    seq          BIGSERIAL,
    thread_id    TEXT NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
    workspace_id TEXT NOT NULL DEFAULT '',
    user_id      TEXT NOT NULL DEFAULT '',  -- the person the sending agent acts for ('' = the server)
    message      TEXT NOT NULL,
    attachments  JSONB NOT NULL DEFAULT '[]',
    source       JSONB,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    due_at       TIMESTAMPTZ,
    turn_id      TEXT NOT NULL DEFAULT '',
    read_at      TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_thread_notes_waiting ON thread_notes (thread_id, seq) WHERE read_at IS NULL;
