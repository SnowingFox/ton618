-- 093_cloud_snapshot_build_user.sql (TON-371): whose Git access a snapshot build clones with. A
-- build runs in the background, after the turn or request that asked for it. '' = nobody (rows
-- queued by an older binary): only a public repository can be cloned then.
-- Metadata-only (constant default): no table rewrite. Older binaries never read the column.
ALTER TABLE cloud_snapshots ADD COLUMN IF NOT EXISTS build_user_id TEXT NOT NULL DEFAULT '';
