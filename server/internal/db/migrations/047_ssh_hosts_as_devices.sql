-- 047_ssh_hosts_as_devices.sql (TON-160): an SSH host is a device of its own.
--
-- Each SSH host gets a node row (kind 'ssh', owner and access like any device) and its target
-- runs on that node. The server connects to it with the key stored for it, sealed in
-- ssh_key_enc (grants.SecretBox, AAD "execution_target_ssh_key:<target id>"), write-only
-- through the API, and checks the host key pinned on first connect (ssh_config.hostKey). It no
-- longer uses ~/.ssh/config, the ssh-agent or key files of the computer it ran on.
ALTER TABLE execution_targets ADD COLUMN IF NOT EXISTS ssh_key_enc BYTEA;

-- Hosts added before TON-160 keep their rows, threads and projects. They were workspace-wide,
-- so their node has no owner and is shared; with no stored key they show "Needs a key" until
-- someone with access adds one.
INSERT INTO nodes (id, workspace_id, name, hostname, os, arch, embedded, status, version,
    capabilities, kind, owner_user_id, access, last_seen_at, created_at, updated_at)
SELECT 'ssh-' || t.id, t.workspace_id, t.name,
    COALESCE(NULLIF(t.ssh_config->>'host', ''), NULLIF(t.ssh_config->>'hostAlias', ''), ''),
    '', '', FALSE, 'offline', '', '["ssh"]'::jsonb, 'ssh', '', 'shared', NOW(), t.created_at, NOW()
FROM execution_targets t
WHERE t.kind = 'ssh' AND t.node_id NOT LIKE 'ssh-%'
ON CONFLICT (id) DO NOTHING;

UPDATE execution_targets
SET node_id = 'ssh-' || id, status = 'offline', error = '', updated_at = NOW()
WHERE kind = 'ssh' AND node_id NOT LIKE 'ssh-%';
