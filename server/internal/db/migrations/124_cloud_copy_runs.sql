-- 124_cloud_copy_runs.sql (TON-362): every start of a sandbox for a copy of its disk, so that copies stay within their limits: per
-- sandbox and day, and per service and day, over all servers. We pay for that time, never the person.
--
-- seconds: what the run may take while it is under way, then what it took. The run of a server that died keeps the first
-- number until its sandbox sleeps. A start that never woke the sandbox has no row. No reference to the sandbox: what was spent stays spent when it is
-- deleted. Rows go after 30 days.
CREATE TABLE IF NOT EXISTS cloud_copy_runs (
    sandbox_id TEXT NOT NULL,
    op_seq     BIGINT NOT NULL,                                 -- the claim of the copy
    service_id TEXT NOT NULL,
    began_at   TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    ended_at   TIMESTAMPTZ,
    seconds    INTEGER NOT NULL,
    PRIMARY KEY (sandbox_id, op_seq)
);
CREATE INDEX IF NOT EXISTS cloud_copy_runs_service ON cloud_copy_runs (service_id, began_at);

-- digest: of the list of the work that the copy has. A look at the sandbox with the same one has found nothing new. Empty: a copy
-- from before this column, which is like no other.
ALTER TABLE cloud_saves ADD COLUMN IF NOT EXISTS digest TEXT NOT NULL DEFAULT '';
