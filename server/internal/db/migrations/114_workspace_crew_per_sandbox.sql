-- 114_workspace_crew_per_sandbox.sql (TON-430): how many crew threads may work in one cloud sandbox, 1 to 5. 1 = never
-- share. NULL = nobody has set it.
ALTER TABLE workspaces ADD COLUMN IF NOT EXISTS cloud_crew_per_sandbox SMALLINT;
