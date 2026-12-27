-- When somebody last used an open terminal or desktop of a sandbox (TON-583). One row per sandbox, so that several tabs, people
-- and servers share it. input_at: a key, the pointer, or the click that opened it. active_at: output, or a program that was
-- seen running in the foreground. A new table that no older binary reads.
CREATE TABLE IF NOT EXISTS cloud_screens (
    sandbox_id TEXT PRIMARY KEY REFERENCES cloud_sandboxes(id) ON DELETE CASCADE,
    input_at   TIMESTAMPTZ NOT NULL DEFAULT 'epoch',
    active_at  TIMESTAMPTZ NOT NULL DEFAULT 'epoch'
);
