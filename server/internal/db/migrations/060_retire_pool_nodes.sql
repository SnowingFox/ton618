-- 060_retire_pool_nodes.sql (TON-207): pool nodes hosted the docker machines, which are retired.
-- An existing pool host becomes a plain shared device: kind 'device' (access stays 'shared') with
-- its own execution target `tgt-<node id>` like every paired device (036), so threads can run on
-- it. Its daemon keeps its node token (kind pool tokens still authenticate it as that node).
UPDATE nodes SET kind = 'device', access = 'shared', updated_at = NOW()
WHERE kind = 'pool' AND revoked_at IS NULL;

INSERT INTO execution_targets (id, workspace_id, node_id, name, kind, status, default_cwd,
    harnesses, env, error, is_default, created_at, updated_at)
SELECT 'tgt-' || n.id, n.workspace_id, n.id, n.name, 'local', 'unknown', '',
    '[]'::jsonb, '{}'::jsonb, '', FALSE, NOW(), NOW()
FROM nodes n
WHERE n.kind = 'device' AND n.id LIKE 'pool-%' AND n.revoked_at IS NULL
ON CONFLICT (id) DO NOTHING;
