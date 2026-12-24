-- 115_cloud_shared_saves.sql (TON-430): the server itself saves the work of threads that share a sandbox.
-- Where the work of a member belongs, as it was when its checkout was made. '' = not known, then nothing is saved for it.
ALTER TABLE cloud_sandbox_members ADD COLUMN IF NOT EXISTS project_id TEXT NOT NULL DEFAULT '';
ALTER TABLE cloud_sandbox_members ADD COLUMN IF NOT EXISTS repo TEXT NOT NULL DEFAULT '';
ALTER TABLE cloud_sandbox_members ADD COLUMN IF NOT EXISTS branch TEXT NOT NULL DEFAULT '';
ALTER TABLE cloud_sandbox_members ADD COLUMN IF NOT EXISTS git_person TEXT NOT NULL DEFAULT '';
-- While the server publishes a member's work, no read-only side thread gets a hold (TON-257).
ALTER TABLE cloud_sandboxes ADD COLUMN IF NOT EXISTS publish_until TIMESTAMPTZ;
ALTER TABLE cloud_sandboxes ADD COLUMN IF NOT EXISTS publish_seq BIGINT NOT NULL DEFAULT 0;
