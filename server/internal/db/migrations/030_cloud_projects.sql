-- 030_cloud_projects.sql: cloud-first projects (TON-74).
--
-- A project added from GitHub without a device has no execution target: its repository is
-- checked out on whichever cloud machine a thread runs on (/workspace/<name>), and the server
-- reads it through the GitHub App. target_id NULL means "no device; cloud only".
ALTER TABLE projects ALTER COLUMN target_id DROP NOT NULL;
