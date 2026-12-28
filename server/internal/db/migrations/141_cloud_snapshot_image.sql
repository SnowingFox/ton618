-- 141_cloud_snapshot_image.sql (TON-610): the project's own base image that a snapshot was built from, '' for the service's
-- default. A sandbox starts only from a snapshot of the image that its project has now.
ALTER TABLE cloud_snapshots ADD COLUMN IF NOT EXISTS image TEXT NOT NULL DEFAULT '';
