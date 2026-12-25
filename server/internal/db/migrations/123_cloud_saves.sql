-- 123_cloud_saves.sql (TON-362): copies of a cloud sandbox's disk that the server has read back and checked. The files are in a
-- folder of their own (TON618_CLOUD_SAVES_DIR), one per row, named by its id.
--
-- storing: its bytes are on their way. staged: read back and checked, but its sandbox may still run on. kept: its sandbox was
-- paused right after it, so nothing has changed since; only this one is a copy that counts.
--
-- An attempt takes its number before its first byte, so a late result can never take the place of a newer one, and what is
-- under way counts for the limits. A file without a row is deleted.
CREATE TABLE IF NOT EXISTS cloud_saves (
    id            TEXT PRIMARY KEY,                      -- sav_<...>, also the name of the file
    workspace_id  TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    owner_user_id TEXT REFERENCES users(id) ON DELETE CASCADE,
    sandbox_id    TEXT NOT NULL REFERENCES cloud_sandboxes(id) ON DELETE CASCADE,
    use_count     BIGINT NOT NULL,                       -- the use of the sandbox whose work it has
    op_seq        BIGINT NOT NULL,                       -- the claim it was made under
    number        BIGINT NOT NULL,                       -- grows with every attempt for the disk (cloud_sandboxes.copy_number)
    state         TEXT NOT NULL DEFAULT 'storing' CHECK (state IN ('storing', 'staged', 'kept')),
    bytes         BIGINT NOT NULL,                       -- reserved while storing, then what the file has
    sha256        TEXT NOT NULL DEFAULT '',
    complete      BOOLEAN NOT NULL DEFAULT FALSE,        -- everything came back when it was checked
    report        JSONB NOT NULL DEFAULT '{}',           -- what it doesn't have, by name
    storing_until TIMESTAMPTZ,                           -- after that nobody is storing it any more
    created_at    TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    checked_at    TIMESTAMPTZ,
    UNIQUE (sandbox_id, number)
);
CREATE INDEX IF NOT EXISTS idx_cloud_saves_owner ON cloud_saves(owner_user_id);
CREATE INDEX IF NOT EXISTS idx_cloud_saves_workspace ON cloud_saves(workspace_id);

-- Whose work is in it: every thread that ever worked on the disk (TON-430). Nobody reads a copy without the right to open all
-- of them. When one of them or its project is deleted, the copy goes with it: the work of the others can't be taken out of it,
-- and nobody could show any more that they may read it.
CREATE TABLE IF NOT EXISTS cloud_save_threads (
    save_id    TEXT NOT NULL REFERENCES cloud_saves(id) ON DELETE CASCADE,
    thread_id  TEXT NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
    project_id TEXT REFERENCES projects(id) ON DELETE CASCADE,
    PRIMARY KEY (save_id, thread_id)
);
CREATE INDEX IF NOT EXISTS idx_cloud_save_threads_thread ON cloud_save_threads(thread_id);
CREATE INDEX IF NOT EXISTS idx_cloud_save_threads_project ON cloud_save_threads(project_id);

CREATE OR REPLACE FUNCTION ton618_cloud_save_loses_thread() RETURNS trigger AS $$
BEGIN
    DELETE FROM cloud_saves WHERE id = OLD.save_id;
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;
CREATE OR REPLACE TRIGGER trg_cloud_save_loses_thread
    AFTER DELETE ON cloud_save_threads FOR EACH ROW EXECUTE FUNCTION ton618_cloud_save_loses_thread();

-- copy_op: the claim (op_seq) of the last copy that began, negative when somebody asked for its end, 0 after the next wake or use. A sandbox that is "resuming" under
-- that claim is only copied, and for everybody else it still sleeps.
-- copy_use, copy_fails, copy_next: how many copies of the work of that use have failed, and when the next one may begin.
-- copy_number: the last number that was given to an attempt. It is never given again, also when that attempt has failed.
-- copy_seconds: how long the sandbox has run for copies, all together. That is our cost and never in run_seconds, cost_micros or a bill.
ALTER TABLE cloud_sandboxes
    ADD COLUMN IF NOT EXISTS copy_op     BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS copy_number BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS copy_use    BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS copy_fails  INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS copy_next   TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS copy_seconds BIGINT NOT NULL DEFAULT 0;
