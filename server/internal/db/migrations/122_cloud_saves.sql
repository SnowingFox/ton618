-- 122_cloud_saves.sql (TON-362): saves of a cloud sandbox's work that the server has read back and checked. The files are in
-- a folder of their own (TON618_CLOUD_SAVES_DIR), one per row, named by its id.
--
-- storing: its bytes are on their way. staged: read back and checked, but its sandbox may still run on. kept: its sandbox was
-- paused right after it, so nothing has changed since; only this one is a save of the thread.
--
-- An attempt takes its number before its first byte, so a late result can never take the place of a newer one, and what is
-- under way counts for the limits. A row goes with its thread, its project or its person. A file without a row is deleted.
CREATE TABLE IF NOT EXISTS cloud_saves (
    id            TEXT PRIMARY KEY,                      -- sav_<...>, also the name of the file
    workspace_id  TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    thread_id     TEXT NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
    project_id    TEXT REFERENCES projects(id) ON DELETE CASCADE,
    owner_user_id TEXT REFERENCES users(id) ON DELETE CASCADE,
    sandbox_id    TEXT NOT NULL REFERENCES cloud_sandboxes(id) ON DELETE CASCADE,
    use_count     BIGINT NOT NULL,                       -- the use of the sandbox whose work it has
    op_seq        BIGINT NOT NULL,                       -- the claim it was made under
    number        BIGINT NOT NULL,                       -- grows with every attempt for the thread
    state         TEXT NOT NULL DEFAULT 'storing' CHECK (state IN ('storing', 'staged', 'kept')),
    bytes         BIGINT NOT NULL,                       -- reserved while storing, then what the file has
    sha256        TEXT NOT NULL DEFAULT '',
    complete      BOOLEAN NOT NULL DEFAULT FALSE,        -- everything came back when it was checked
    report        JSONB NOT NULL DEFAULT '{}',           -- what it doesn't have, by name
    storing_until TIMESTAMPTZ,                           -- after that nobody is storing it any more
    created_at    TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    checked_at    TIMESTAMPTZ,
    UNIQUE (thread_id, number)
);
-- The last number that a thread has given to an attempt. It is never given again, also when that attempt has failed.
CREATE TABLE IF NOT EXISTS cloud_save_numbers (
    thread_id TEXT PRIMARY KEY REFERENCES threads(id) ON DELETE CASCADE,
    last      BIGINT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_cloud_saves_sandbox ON cloud_saves(sandbox_id);
CREATE INDEX IF NOT EXISTS idx_cloud_saves_project ON cloud_saves(project_id);
CREATE INDEX IF NOT EXISTS idx_cloud_saves_owner ON cloud_saves(owner_user_id);
CREATE INDEX IF NOT EXISTS idx_cloud_saves_workspace ON cloud_saves(workspace_id);
