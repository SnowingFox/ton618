-- 088_cloud_work_saved.sql (TON-362): cloud work is never lost with its sandbox.
--
-- cloud_sandboxes: whether the project's files were restored into the sandbox, whether anybody
--   used it, and how its last save went. "nothing" (nothing to save) and "failed" (could not
--   save) are different: a sandbox whose work could not be saved is paused, never deleted.
-- cloud_thread_sync.workspace_*: files under the sandbox's workspace that are outside the
--   project checkout (all of them for a thread with no git remote and no uploaded folder).

ALTER TABLE cloud_sandboxes
    ADD COLUMN IF NOT EXISTS files_state    TEXT NOT NULL DEFAULT '',   -- '' | 'restoring' | 'ready' | 'failed'
    ADD COLUMN IF NOT EXISTS files_error    TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS checkout_path  TEXT NOT NULL DEFAULT '',   -- the project's directory in the sandbox ('' = no project files)
    ADD COLUMN IF NOT EXISTS used_at        TIMESTAMPTZ,                -- last turn, shell or desktop (NULL = nobody used it)
    ADD COLUMN IF NOT EXISTS save_state     TEXT NOT NULL DEFAULT '',   -- '' (not saved since used) | 'saved' | 'nothing' | 'failed'
    ADD COLUMN IF NOT EXISTS save_error     TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS saved_at       TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS save_failed_at TIMESTAMPTZ,                -- first failure since the last good save: bounds how long it is kept
    ADD COLUMN IF NOT EXISTS save_attempts  INTEGER NOT NULL DEFAULT 0;

ALTER TABLE cloud_thread_sync
    ADD COLUMN IF NOT EXISTS workspace_blob_key TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS workspace_sha256   TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS workspace_bytes    BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS workspace_summary  JSONB NOT NULL DEFAULT '{}'::jsonb,
    ADD COLUMN IF NOT EXISTS workspace_at       TIMESTAMPTZ;

-- Sandboxes alive during the upgrade that somebody worked in: they hold what they hold, and it has
-- to be saved. The others get their files when they are opened. Bounded by the live sandboxes.
UPDATE cloud_sandboxes s
SET used_at = COALESCE(s.last_active_at, s.started_at, s.requested_at), files_state = 'ready'
WHERE s.used_at IS NULL AND s.state NOT IN ('killed', 'failed')
  AND EXISTS (SELECT 1 FROM cloud_sandbox_events e
              WHERE e.sandbox_id = s.id AND e.type IN ('turn_started', 'shell_opened', 'desktop_opened'));
