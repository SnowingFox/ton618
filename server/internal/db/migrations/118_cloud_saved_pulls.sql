-- 118_cloud_saved_pulls.sql (TON-469): the pull requests on GitHub that have the work of a sandbox's last use, where no branch
-- has it any more. The thread names them when the sandbox has ended. Empty = a branch has it, or nobody looked.
ALTER TABLE cloud_sandboxes ADD COLUMN IF NOT EXISTS saved_pulls INTEGER[] NOT NULL DEFAULT '{}';
