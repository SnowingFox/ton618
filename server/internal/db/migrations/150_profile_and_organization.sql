-- 150_profile_and_organization.sql (TON-622): a person's own name and picture, and the logo and issue prefix of an
-- organization. Only new columns with constant defaults: no table is rewritten, and the previous binary ignores them.

-- Set once the person chose it in Settings: the next sign-in with GitHub, Google or SSO leaves it alone.
ALTER TABLE users ADD COLUMN IF NOT EXISTS name_is_own BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE users ADD COLUMN IF NOT EXISTS avatar_is_own BOOLEAN NOT NULL DEFAULT FALSE;

ALTER TABLE workspaces ADD COLUMN IF NOT EXISTS logo_url TEXT NOT NULL DEFAULT '';
-- '' is the default prefix, ISS. Only for issues without a project; a project has its own.
ALTER TABLE workspaces ADD COLUMN IF NOT EXISTS issue_prefix TEXT NOT NULL DEFAULT '';
