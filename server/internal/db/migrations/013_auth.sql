-- 013_auth.sql: API keys (official API + CLI), node tokens (machine daemons, paired devices),
-- device pairing codes. Secrets are stored as sha256 hashes; only a prefix is kept for display.

CREATE TABLE IF NOT EXISTS api_keys (
    id            TEXT PRIMARY KEY,
    workspace_id  TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id       TEXT NOT NULL DEFAULT '',
    name          TEXT NOT NULL,
    prefix        TEXT NOT NULL,                 -- 'ton_sk_ab12cd' shown in UI
    secret_hash   TEXT NOT NULL UNIQUE,
    scopes        JSONB NOT NULL DEFAULT '[]'::jsonb, -- auth.Scope values
    kind          TEXT NOT NULL DEFAULT 'user',  -- 'user' | 'service'
    rate_limit_rpm INTEGER NOT NULL DEFAULT 0,   -- 0 = plan default
    last_used_at  TIMESTAMPTZ,
    expires_at    TIMESTAMPTZ,
    revoked_at    TIMESTAMPTZ,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_api_keys_workspace ON api_keys(workspace_id);

CREATE TABLE IF NOT EXISTS node_tokens (
    id            TEXT PRIMARY KEY,
    workspace_id  TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    node_id       TEXT NOT NULL,                 -- the only node id this token may register as
    kind          TEXT NOT NULL,                 -- 'machine' | 'device' | 'pool'
    machine_id    TEXT NOT NULL DEFAULT '',
    generation    BIGINT NOT NULL DEFAULT 0,     -- machine tokens are fenced to one instance generation
    secret_hash   TEXT NOT NULL UNIQUE,
    label         TEXT NOT NULL DEFAULT '',
    last_used_at  TIMESTAMPTZ,
    expires_at    TIMESTAMPTZ,
    revoked_at    TIMESTAMPTZ,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_node_tokens_node ON node_tokens(node_id);

CREATE TABLE IF NOT EXISTS device_pairings (
    id            TEXT PRIMARY KEY,
    workspace_id  TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    code          TEXT NOT NULL UNIQUE,          -- short human code 'ABCD-1234'
    poll_secret_hash TEXT NOT NULL,              -- the daemon polls with this
    hostname      TEXT NOT NULL DEFAULT '',
    os            TEXT NOT NULL DEFAULT '',
    arch          TEXT NOT NULL DEFAULT '',
    requested_name TEXT NOT NULL DEFAULT '',
    kind          TEXT NOT NULL DEFAULT 'device', -- 'device' | 'pool'
    status        TEXT NOT NULL DEFAULT 'pending', -- pending|approved|rejected|expired|claimed
    node_id       TEXT NOT NULL DEFAULT '',
    approved_by   TEXT NOT NULL DEFAULT '',
    expires_at    TIMESTAMPTZ NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Node registry gains ownership/sharing for paired devices (Capy: personal vs shared).
ALTER TABLE nodes ADD COLUMN IF NOT EXISTS kind TEXT NOT NULL DEFAULT 'daemon'; -- embedded|daemon|device|pool|machine
ALTER TABLE nodes ADD COLUMN IF NOT EXISTS owner_user_id TEXT NOT NULL DEFAULT '';
ALTER TABLE nodes ADD COLUMN IF NOT EXISTS access TEXT NOT NULL DEFAULT 'personal'; -- personal|shared
ALTER TABLE nodes ADD COLUMN IF NOT EXISTS revoked_at TIMESTAMPTZ;
