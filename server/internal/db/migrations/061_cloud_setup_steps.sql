-- 061_cloud_setup_steps.sql (TON-209): what a cloud sandbox did to get ready, kept for review.
--
-- turns.setup_status: the Setup environment block of the turn that ran it (the thread keeps only
--   the newest in threads.checkout_status), so every turn still shows its own steps after a
--   reload: every injection step, skipped ones with their reason, and the snapshot line.
-- cloud_snapshots.build_steps / build_request_id: the last (or running) prebuild's steps (start
--   sandbox, clone, initialize, scrub, snapshot, saved) with status, duration, commit, bytes and
--   the build sandbox's request id; a failed step keeps the last lines of its log.
-- workspaces.cloud_default_size: the workspace's default cloud sandbox size (an id from the
--   deployment's size ladder, '' = the deployment default). Project environments override it.
ALTER TABLE turns ADD COLUMN IF NOT EXISTS setup_status JSONB;
ALTER TABLE cloud_snapshots ADD COLUMN IF NOT EXISTS build_steps JSONB NOT NULL DEFAULT '[]'::jsonb;
ALTER TABLE cloud_snapshots ADD COLUMN IF NOT EXISTS build_request_id TEXT NOT NULL DEFAULT '';
ALTER TABLE workspaces ADD COLUMN IF NOT EXISTS cloud_default_size TEXT NOT NULL DEFAULT '';
