-- When somebody last used an open terminal or desktop of a sandbox (TON-583). One row per sandbox, so that several tabs, people
-- and servers share it. input_at: a key, the pointer, or the click that opened it. active_at: output, or a program that was
-- seen running in the foreground. A new table that no older binary reads.
CREATE TABLE IF NOT EXISTS cloud_screens (
    sandbox_id TEXT PRIMARY KEY REFERENCES cloud_sandboxes(id) ON DELETE CASCADE,
    input_at   TIMESTAMPTZ NOT NULL DEFAULT 'epoch',
    active_at  TIMESTAMPTZ NOT NULL DEFAULT 'epoch'
);

-- Terminals that are open while this version is installed: nobody wrote down when they were last used, so that counts as now.
-- Else a program that runs in one would end a few minutes later.
INSERT INTO cloud_screens (sandbox_id, input_at)
SELECT s.id, now() FROM cloud_sandboxes s
WHERE s.state = 'running' AND EXISTS (SELECT 1 FROM cloud_shell_connections c
    WHERE c.sandbox_id = s.id AND COALESCE(c.left_at, c.seen_at) > now() - INTERVAL '15 minutes')
ON CONFLICT (sandbox_id) DO NOTHING;
