-- 122_cloud_sandbox_wakes.sql (TON-487): the provider calls under way that may wake a sandbox whose row says "running". Its
-- provider can have paused it unnoticed, so while such a call is open no server knows since when it runs, and none bills it.
-- The row goes with the answer. The one of a server that died counts until its time is over.
CREATE TABLE IF NOT EXISTS cloud_sandbox_wakes (
    id         TEXT PRIMARY KEY,
    sandbox_id TEXT NOT NULL REFERENCES cloud_sandboxes(id) ON DELETE CASCADE,
    until      TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS cloud_sandbox_wakes_sandbox ON cloud_sandbox_wakes (sandbox_id);

-- metered_at is then only the end of the last bill, and nobody knows when the next one begins. It is not emptied for that: an
-- older server bills a sandbox without it from its last start, which can be hours ago.
ALTER TABLE cloud_sandboxes ADD COLUMN IF NOT EXISTS metered_unknown BOOLEAN NOT NULL DEFAULT FALSE;
