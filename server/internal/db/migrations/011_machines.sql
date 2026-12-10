-- 011_machines.sql: cloud machines (logical), instances (provider resources), leases,
-- checkpoints. A Machine is stable (id, target, node `machine-<id>`); Instances come and go.
-- Persistent devboxes (ssh / paired daemons / this computer) are plain execution_targets and
-- never appear here.

CREATE TABLE IF NOT EXISTS machines (
    id                 TEXT PRIMARY KEY,
    workspace_id       TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    owner_user_id      TEXT NOT NULL DEFAULT '',
    project_id         TEXT REFERENCES projects(id) ON DELETE SET NULL,
    environment_id     TEXT NOT NULL DEFAULT '',
    target_id          TEXT REFERENCES execution_targets(id) ON DELETE SET NULL,
    name               TEXT NOT NULL,
    provider           TEXT NOT NULL,                 -- 'docker' | 'cloudflare' | 'aws'
    pool_node_id       TEXT NOT NULL DEFAULT '',      -- docker: node whose docker daemon hosts it
    size               TEXT NOT NULL DEFAULT 'small', -- machines.Sizes key
    image              TEXT NOT NULL DEFAULT '',
    state              TEXT NOT NULL DEFAULT 'provisioning',
    state_reason       TEXT NOT NULL DEFAULT '',
    state_version      BIGINT NOT NULL DEFAULT 0,     -- CAS for every state transition
    generation         BIGINT NOT NULL DEFAULT 0,     -- bumps on every new instance (fencing)
    desired_state      TEXT NOT NULL DEFAULT 'ready', -- 'ready' | 'sleeping' | 'deleted'
    keep_awake_until   TIMESTAMPTZ,
    last_active_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    awake_since        TIMESTAMPTZ,
    slept_at           TIMESTAMPTZ,
    hibernated_at      TIMESTAMPTZ,
    reclaimed_at       TIMESTAMPTZ,
    last_checkpoint_id TEXT NOT NULL DEFAULT '',
    prebuild_id        TEXT NOT NULL DEFAULT '',
    error              TEXT NOT NULL DEFAULT '',
    metadata           JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at         TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_machines_workspace ON machines(workspace_id, created_at);
CREATE INDEX IF NOT EXISTS idx_machines_state ON machines(state);
CREATE UNIQUE INDEX IF NOT EXISTS idx_machines_target ON machines(target_id) WHERE target_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS machine_instances (
    id            TEXT PRIMARY KEY,
    machine_id    TEXT NOT NULL REFERENCES machines(id) ON DELETE CASCADE,
    generation    BIGINT NOT NULL,
    provider      TEXT NOT NULL,
    provider_ref  TEXT NOT NULL DEFAULT '',   -- docker container id/name, CF sandbox name, EC2 id
    volume_ref    TEXT NOT NULL DEFAULT '',   -- docker named volume; '' when the provider has none
    state         TEXT NOT NULL DEFAULT 'creating', -- creating|running|stopped|destroyed|failed
    started_at    TIMESTAMPTZ,
    stopped_at    TIMESTAMPTZ,
    destroyed_at  TIMESTAMPTZ,
    error         TEXT NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (machine_id, generation)
);

CREATE TABLE IF NOT EXISTS machine_leases (
    id          TEXT PRIMARY KEY,
    machine_id  TEXT NOT NULL REFERENCES machines(id) ON DELETE CASCADE,
    kind        TEXT NOT NULL,                -- agent_run|manual|checkpoint|prebuild|boot|terminal|preview
    holder      TEXT NOT NULL DEFAULT '',     -- turn id, user id, job id
    generation  BIGINT NOT NULL DEFAULT 0,
    expires_at  TIMESTAMPTZ NOT NULL,
    max_until   TIMESTAMPTZ,
    released_at TIMESTAMPTZ,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_machine_leases_active ON machine_leases(machine_id) WHERE released_at IS NULL;

CREATE TABLE IF NOT EXISTS machine_checkpoints (
    id            TEXT PRIMARY KEY,
    machine_id    TEXT NOT NULL REFERENCES machines(id) ON DELETE CASCADE,
    kind          TEXT NOT NULL,              -- 'portable' | 'native'
    generation    BIGINT NOT NULL DEFAULT 0,
    reason        TEXT NOT NULL DEFAULT '',   -- idle|manual|turn|before_hibernate|cf_sleep
    manifest_key  TEXT NOT NULL DEFAULT '',   -- BlobStore key of the manifest (portable)
    native_ref    TEXT NOT NULL DEFAULT '',   -- provider snapshot id/image (native)
    content_hash  TEXT NOT NULL DEFAULT '',   -- skip when unchanged
    size_bytes    BIGINT NOT NULL DEFAULT 0,
    file_count    INTEGER NOT NULL DEFAULT 0,
    status        TEXT NOT NULL DEFAULT 'committed', -- 'pending' | 'committed' | 'failed'
    error         TEXT NOT NULL DEFAULT '',
    expires_at    TIMESTAMPTZ,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_machine_checkpoints_machine ON machine_checkpoints(machine_id, created_at DESC);

ALTER TABLE threads ADD COLUMN IF NOT EXISTS machine_id TEXT NOT NULL DEFAULT '';
