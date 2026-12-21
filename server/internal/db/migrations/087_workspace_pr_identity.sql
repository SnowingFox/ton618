-- 087_workspace_pr_identity.sql (TON-348): the identity agents push and open pull requests with.
--   NULL       = auto: the workspace GitHub App's bot when an installation covers the repository,
--                else the device's own git login (today's behaviour);
--   'app'      = always the App bot (no host gh/git credentials for GitHub repositories);
--   'device'   = the device's own git/gh login (compatibility mode).
-- Metadata-only (nullable, no default): no table rewrite, safe for a hot reload while the previous
-- binary still serves; older binaries never read the column.
ALTER TABLE workspaces ADD COLUMN IF NOT EXISTS pr_identity TEXT;
