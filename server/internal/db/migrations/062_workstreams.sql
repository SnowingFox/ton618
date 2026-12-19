-- 062_workstreams.sql (TON-228): Workstreams = team captains.
--
-- threads.captain_kind: '' for a personal captain, 'workstream' for a team captain that several
--   members chat with (members = creator + editor_user_ids). Workstreams run only on the
--   workspace cloud target. Set only at create.
-- threads.bot_home_snapshot: a cloud captain's SOUL/MEMORY/CREW/NOTES text, saved at turn end so a
--   reclaimed sandbox comes back with its memory (capped, text only; artifacts live in Drive).
-- thread_queued_messages: what a member sent while another member's turn was running. Every member
--   sees it; it is sent, in order, when the turn ends (consecutive messages of one person merge).
ALTER TABLE threads ADD COLUMN IF NOT EXISTS captain_kind TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_threads_workstreams ON threads (workspace_id) WHERE captain_kind = 'workstream';
ALTER TABLE threads ADD COLUMN IF NOT EXISTS bot_home_snapshot JSONB;

CREATE TABLE IF NOT EXISTS thread_queued_messages (
    id           TEXT PRIMARY KEY,
    thread_id    TEXT NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
    workspace_id TEXT NOT NULL,
    user_id      TEXT NOT NULL,
    message      TEXT NOT NULL DEFAULT '',
    attachments  JSONB NOT NULL DEFAULT '[]'::jsonb,
    source       JSONB,
    intent       TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_thread_queued_messages_thread ON thread_queued_messages (thread_id, created_at, id);
