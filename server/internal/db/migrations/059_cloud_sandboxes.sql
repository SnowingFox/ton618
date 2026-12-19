-- 059_cloud_sandboxes.sql (TON-203): Cloud = sandboxes. docs/cloud/CONTRACT.md.
--
-- cloud_services: configured provider endpoints (a provider type can have several; creates try
--   them in priority order). Operator-only. The API key is write-only and sealed at rest
--   (api_key_enc, AAD "cloud_service:<id>"; api_key stays empty when a sealer is configured).
-- cloud_sandboxes: one row per provider sandbox, kept forever as history.
-- cloud_sandbox_events: append-only lifecycle log (E2B-shaped), each row with the request id
--   of the call that caused it.
-- cloud_snapshots: one latest snapshot per (workspace, repo remote, branch), shared across
--   projects on that repo; unused for 14 days → expired (no history, no checkpoints).

CREATE TABLE IF NOT EXISTS cloud_services (
    id                   TEXT PRIMARY KEY,
    name                 TEXT NOT NULL,
    provider             TEXT NOT NULL,                 -- 'e2b' | 'fake'
    enabled              BOOLEAN NOT NULL DEFAULT TRUE,
    priority             INTEGER NOT NULL DEFAULT 0,    -- lower is tried first
    max_running          INTEGER NOT NULL DEFAULT 0,    -- 0 = no cap
    source               TEXT NOT NULL DEFAULT 'db',    -- 'db' | 'env'
    config               JSONB NOT NULL DEFAULT '{}'::jsonb, -- endpoint config (no secrets)
    api_key              TEXT NOT NULL DEFAULT '',      -- plaintext only without a sealer
    api_key_enc          BYTEA,
    api_key_hint         TEXT NOT NULL DEFAULT '',      -- last 4 chars, for the admin UI
    sizes                JSONB NOT NULL DEFAULT '[]'::jsonb,
    capabilities         JSONB NOT NULL DEFAULT '{}'::jsonb, -- last detected
    health               TEXT NOT NULL DEFAULT 'unknown',
    health_error         TEXT NOT NULL DEFAULT '',
    last_checked_at      TIMESTAMPTZ,
    latency_ms           BIGINT NOT NULL DEFAULT 0,
    consecutive_failures INTEGER NOT NULL DEFAULT 0,
    circuit_open_until   TIMESTAMPTZ,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_cloud_services_name ON cloud_services(provider, lower(name));

CREATE TABLE IF NOT EXISTS cloud_sandboxes (
    id                 TEXT PRIMARY KEY,                -- sbx_<...>; also the provider idempotency key
    request_id         TEXT NOT NULL,                   -- req_<...>; X-Request-Id on every provider call
    workspace_id       TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    owner_user_id      TEXT NOT NULL DEFAULT '',
    kind               TEXT NOT NULL DEFAULT 'thread',  -- 'thread' | 'prebuild'
    thread_id          TEXT NOT NULL DEFAULT '',
    project_id         TEXT NOT NULL DEFAULT '',
    first_turn_id      TEXT NOT NULL DEFAULT '',
    provider           TEXT NOT NULL DEFAULT '',
    service_id         TEXT NOT NULL DEFAULT '',        -- pinned once created ('' until then)
    provider_ref       TEXT NOT NULL DEFAULT '',        -- provider sandbox id
    provider_domain    TEXT NOT NULL DEFAULT '',
    access_token       TEXT NOT NULL DEFAULT '',        -- plaintext only without a sealer
    access_token_enc   BYTEA,                           -- sealed, AAD "cloud_sandbox:<id>"
    region             TEXT NOT NULL DEFAULT '',
    template           TEXT NOT NULL DEFAULT '',
    started_from       TEXT NOT NULL DEFAULT '',        -- 'snapshot' | 'template'
    snapshot_ref       TEXT NOT NULL DEFAULT '',        -- snapshot it started from, if any
    agent_version      TEXT NOT NULL DEFAULT '',
    size               TEXT NOT NULL DEFAULT '',
    vcpu               INTEGER NOT NULL DEFAULT 0,
    memory_mb          INTEGER NOT NULL DEFAULT 0,
    disk_mb            INTEGER NOT NULL DEFAULT 0,
    state              TEXT NOT NULL DEFAULT 'requested',
    state_version      BIGINT NOT NULL DEFAULT 0,       -- CAS on every transition
    state_reason       TEXT NOT NULL DEFAULT '',
    pause_mode         TEXT NOT NULL DEFAULT '',        -- 'full' | 'filesystem'
    execution_seq      INTEGER NOT NULL DEFAULT 0,      -- bumps on every create/resume
    attempts           INTEGER NOT NULL DEFAULT 0,      -- services a create tried
    busy_holder        TEXT NOT NULL DEFAULT '',        -- turn id (or 'prebuild') holding it now
    unavailable        BOOLEAN NOT NULL DEFAULT FALSE,  -- its service is down right now
    node_id            TEXT NOT NULL DEFAULT '',
    agent_connected_at TIMESTAMPTZ,
    requested_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    started_at         TIMESTAMPTZ,
    last_running_at    TIMESTAMPTZ,
    last_active_at     TIMESTAMPTZ,
    expires_at         TIMESTAMPTZ,                     -- running: idle action; paused: retention
    paused_at          TIMESTAMPTZ,
    ended_at           TIMESTAMPTZ,
    end_reason         TEXT NOT NULL DEFAULT '',
    run_seconds        BIGINT NOT NULL DEFAULT 0,
    metered_at         TIMESTAMPTZ,
    cost_micros        BIGINT NOT NULL DEFAULT 0,
    metadata           JSONB NOT NULL DEFAULT '{}'::jsonb,
    error              TEXT NOT NULL DEFAULT '',
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_cloud_sandboxes_request ON cloud_sandboxes(request_id);
-- At most one live thread sandbox per thread.
CREATE UNIQUE INDEX IF NOT EXISTS idx_cloud_sandboxes_thread_live ON cloud_sandboxes(thread_id)
    WHERE thread_id <> '' AND kind = 'thread' AND state NOT IN ('killed', 'failed');
CREATE INDEX IF NOT EXISTS idx_cloud_sandboxes_ws ON cloud_sandboxes(workspace_id, requested_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_cloud_sandboxes_owner ON cloud_sandboxes(workspace_id, owner_user_id, requested_at DESC);
CREATE INDEX IF NOT EXISTS idx_cloud_sandboxes_live ON cloud_sandboxes(state) WHERE state NOT IN ('killed', 'failed');
CREATE INDEX IF NOT EXISTS idx_cloud_sandboxes_service ON cloud_sandboxes(service_id) WHERE state NOT IN ('killed', 'failed');
CREATE UNIQUE INDEX IF NOT EXISTS idx_cloud_sandboxes_ref ON cloud_sandboxes(service_id, provider_ref) WHERE provider_ref <> '';

CREATE TABLE IF NOT EXISTS cloud_sandbox_events (
    id                  BIGSERIAL PRIMARY KEY,
    sandbox_id          TEXT NOT NULL REFERENCES cloud_sandboxes(id) ON DELETE CASCADE,
    workspace_id        TEXT NOT NULL,
    type                TEXT NOT NULL,
    from_state          TEXT NOT NULL DEFAULT '',
    to_state            TEXT NOT NULL DEFAULT '',
    reason              TEXT NOT NULL DEFAULT '',
    actor_kind          TEXT NOT NULL DEFAULT 'system',
    actor_id            TEXT NOT NULL DEFAULT '',
    turn_id             TEXT NOT NULL DEFAULT '',
    execution_seq       INTEGER NOT NULL DEFAULT 0,
    request_id          TEXT NOT NULL DEFAULT '',
    provider_request_id TEXT NOT NULL DEFAULT '',
    service_id          TEXT NOT NULL DEFAULT '',
    data                JSONB NOT NULL DEFAULT '{}'::jsonb,
    at                  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_cloud_sandbox_events_sbx ON cloud_sandbox_events(sandbox_id, at, id);
CREATE INDEX IF NOT EXISTS idx_cloud_sandbox_events_request ON cloud_sandbox_events(request_id) WHERE request_id <> '';

-- Snapshots keyed by git: one latest snapshot per (workspace, normalized repo remote, branch).
-- Projects on the same repo share them. No history: a rebuild replaces the row's ref and the old
-- ref is queued in pending_deletes. Unused for GALAXIA_CLOUD_SNAPSHOT_EXPIRE_AFTER (14d) → deleted
-- at its service and the row removed.
CREATE TABLE IF NOT EXISTS cloud_snapshots (
    id                 TEXT PRIMARY KEY,                -- snp_<...>
    workspace_id       TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    repo               TEXT NOT NULL,                   -- normalized remote: host/owner/repo
    branch             TEXT NOT NULL,
    is_default_branch  BOOLEAN NOT NULL DEFAULT FALSE,
    provider           TEXT NOT NULL DEFAULT '',
    service_id         TEXT NOT NULL DEFAULT '',
    size               TEXT NOT NULL DEFAULT '',
    snapshot_ref       TEXT NOT NULL DEFAULT '',        -- current usable snapshot ('' = none)
    snapshot_at        TIMESTAMPTZ,
    snapshot_bytes     BIGINT NOT NULL DEFAULT 0,
    last_used_at       TIMESTAMPTZ,                     -- a sandbox started from it
    source_commit      TEXT NOT NULL DEFAULT '',
    other_repo_commits JSONB NOT NULL DEFAULT '{}'::jsonb,
    inputs_hash        TEXT NOT NULL DEFAULT '',        -- env version, template, size, lockfiles
    status             TEXT NOT NULL DEFAULT 'none',    -- none|queued|building|ready|failed|missing
    trigger            TEXT NOT NULL DEFAULT '',
    pending_trigger    TEXT NOT NULL DEFAULT '',
    build_project_id   TEXT NOT NULL DEFAULT '',        -- project whose setup the build ran
    build_sandbox_id   TEXT NOT NULL DEFAULT '',
    build_started_at   TIMESTAMPTZ,
    build_finished_at  TIMESTAMPTZ,
    build_log          TEXT NOT NULL DEFAULT '',
    error              TEXT NOT NULL DEFAULT '',
    pending_deletes    JSONB NOT NULL DEFAULT '[]'::jsonb, -- [{"serviceId","ref","attempts","lastError"}]
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (workspace_id, repo, branch)
);
CREATE INDEX IF NOT EXISTS idx_cloud_snapshots_pending ON cloud_snapshots(id) WHERE jsonb_array_length(pending_deletes) > 0;

-- Refs from expired (deleted) rows still owed a provider delete: [{"serviceId","ref",...}].
CREATE TABLE IF NOT EXISTS cloud_snapshot_deletes (
    id          BIGSERIAL PRIMARY KEY,
    workspace_id TEXT NOT NULL,
    service_id  TEXT NOT NULL,
    ref         TEXT NOT NULL,
    attempts    INTEGER NOT NULL DEFAULT 0,
    last_error  TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (service_id, ref)
);

-- The plans' included machine minutes are now "included cloud hours" (same column, minutes of
-- 1 vCPU / 4 GiB as before; Cloud meters sandbox seconds against it). Nothing to migrate.

-- A cloud turn keeps the request id (req_…) of the sandbox it ran in or failed to start, so the
-- failure line shows it after a reload.
ALTER TABLE turns ADD COLUMN IF NOT EXISTS sandbox_request_id TEXT NOT NULL DEFAULT '';
