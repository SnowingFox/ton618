-- 110_cloud_sandbox_holds.sql (TON-434): who holds a sandbox for a turn, one row per holder. During a hand-over two
-- servers can hold the same sandbox, and cloud_sandboxes.busy_holder had room for one. The column stays and is no
-- longer read. An older server writes only the column, so it must be stopped before this version starts.
CREATE TABLE IF NOT EXISTS cloud_sandbox_holds (
    sandbox_id TEXT NOT NULL REFERENCES cloud_sandboxes(id) ON DELETE CASCADE,
    server     TEXT NOT NULL,                                   -- one server process
    hold       BIGINT NOT NULL,                                 -- its number there
    holder     TEXT NOT NULL,                                   -- turn id (or 'prebuild')
    since      TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    seen_at    TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),  -- last sign of life of its server
    PRIMARY KEY (sandbox_id, server, hold)
);
