-- 108_cloud_free_use.sql (TON-418): how much of the free Cloud time a person has used in a month, over all their
-- workspaces. One unit is 1 vCPU / 4 GiB. New table only; older binaries never read it.
CREATE TABLE IF NOT EXISTS cloud_free_use (
    user_id      TEXT NOT NULL,
    month        DATE NOT NULL,
    unit_seconds BIGINT NOT NULL DEFAULT 0,
    PRIMARY KEY (user_id, month)
);
