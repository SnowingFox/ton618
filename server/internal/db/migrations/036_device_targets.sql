-- 036_device_targets.sql (TON-89): every paired or desktop-enrolled device (nodes.kind =
-- 'device') gets its own execution target `tgt-<node id>`, so threads and projects can run on
-- it and the new-thread picker lists it. Pool nodes host cloud machines and get none.
INSERT INTO execution_targets (id, workspace_id, node_id, name, kind, status, default_cwd,
    harnesses, env, error, is_default, created_at, updated_at)
SELECT 'tgt-' || n.id, n.workspace_id, n.id, n.name, 'local', 'unknown', '',
    '[]'::jsonb, '{}'::jsonb, '', FALSE, NOW(), NOW()
FROM nodes n
WHERE n.kind = 'device' AND n.revoked_at IS NULL
ON CONFLICT (id) DO NOTHING;
