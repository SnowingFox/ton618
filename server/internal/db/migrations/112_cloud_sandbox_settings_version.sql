-- 112_cloud_sandbox_settings_version.sql (TON-454): with which version of the provider's settings the sandbox was created.
-- Set once, at the create. 0 = not known: every sandbox from before this file.
ALTER TABLE cloud_sandboxes ADD COLUMN IF NOT EXISTS settings_version INTEGER NOT NULL DEFAULT 0;
