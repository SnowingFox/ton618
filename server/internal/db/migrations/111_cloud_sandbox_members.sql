-- 111_cloud_sandbox_members.sql (TON-430): who worked on the disk of a shared sandbox. A sandbox that was never shared has
-- no rows. A row stays until the disk ends, also when its thread left or was deleted (so thread_id has no foreign key): what
-- a thread left on the disk still counts for who may use it.
CREATE TABLE IF NOT EXISTS cloud_sandbox_members (
    sandbox_id TEXT NOT NULL REFERENCES cloud_sandboxes(id) ON DELETE CASCADE,
    thread_id  TEXT NOT NULL,
    joined_at  TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    left_at    TIMESTAMPTZ,                -- it no longer works here
    folder     TEXT NOT NULL DEFAULT '',   -- after it left: where its work is, when the thread no longer says it
    saved_at   TIMESTAMPTZ,                -- after it left: its work is proven saved
    deleted_at TIMESTAMPTZ,                -- its thread was deleted: nobody works on this disk any more
    recover_by TEXT NOT NULL DEFAULT '',   -- who could recover its work at that moment
    PRIMARY KEY (sandbox_id, thread_id)
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_cloud_sandbox_members_now ON cloud_sandbox_members(thread_id) WHERE left_at IS NULL;

-- A read-only side thread holds the sandbox: on every server nobody there gets a credential to write (TON-257).
ALTER TABLE cloud_sandbox_holds ADD COLUMN IF NOT EXISTS side BOOLEAN NOT NULL DEFAULT FALSE;
