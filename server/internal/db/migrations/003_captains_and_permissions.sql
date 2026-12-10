-- 003_captains_and_permissions.sql: Default permission_mode to bypassPermissions and add Captain columns to threads
ALTER TABLE threads ALTER COLUMN permission_mode SET DEFAULT 'bypassPermissions';
ALTER TABLE threads ADD COLUMN IF NOT EXISTS is_captain BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE threads ADD COLUMN IF NOT EXISTS captain_id TEXT;
ALTER TABLE threads ADD COLUMN IF NOT EXISTS captain_description TEXT NOT NULL DEFAULT '';
ALTER TABLE threads ADD COLUMN IF NOT EXISTS captain_avatar JSONB;
CREATE INDEX IF NOT EXISTS idx_threads_captain_id ON threads (captain_id) WHERE captain_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_threads_is_captain ON threads (workspace_id, is_captain) WHERE is_captain = TRUE;
