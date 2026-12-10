-- 012_environments.sql: per-project dev environment recipes (Capy "Dev environment"),
-- versioned with rollback, and prebuilt snapshots keyed by build inputs.

CREATE TABLE IF NOT EXISTS environments (
    id                TEXT PRIMARY KEY,
    workspace_id      TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    project_id        TEXT REFERENCES projects(id) ON DELETE CASCADE,
    name              TEXT NOT NULL,
    current_version   INTEGER NOT NULL DEFAULT 1,
    prebuild_enabled  BOOLEAN NOT NULL DEFAULT FALSE,
    source            TEXT NOT NULL DEFAULT 'app', -- 'app' | 'repo' (.ton618/setup.json)
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_environments_project ON environments(project_id) WHERE project_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS environment_versions (
    environment_id TEXT NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
    version        INTEGER NOT NULL,
    spec           JSONB NOT NULL,              -- machines.EnvironmentSpec
    author         TEXT NOT NULL DEFAULT '',    -- user id, 'agent', or 'repo@<sha>'
    note           TEXT NOT NULL DEFAULT '',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (environment_id, version)
);

CREATE TABLE IF NOT EXISTS prebuilds (
    id             TEXT PRIMARY KEY,
    environment_id TEXT NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
    env_version    INTEGER NOT NULL,
    build_key      TEXT NOT NULL,               -- sha256 of frozen inputs
    provider       TEXT NOT NULL,
    size_tier      TEXT NOT NULL DEFAULT '',    -- disk tier the snapshot was built at
    status         TEXT NOT NULL DEFAULT 'queued', -- queued|building|ready|failed|superseded|test
    is_current     BOOLEAN NOT NULL DEFAULT FALSE,
    native_ref     TEXT NOT NULL DEFAULT '',    -- docker image tag / CF snapshot id
    inputs         JSONB NOT NULL DEFAULT '{}'::jsonb, -- repo commits, image digest, ...
    log            TEXT NOT NULL DEFAULT '',
    error          TEXT NOT NULL DEFAULT '',
    trigger        TEXT NOT NULL DEFAULT 'manual', -- manual|hourly|config|enable
    duration_ms    BIGINT NOT NULL DEFAULT 0,
    started_at     TIMESTAMPTZ,
    completed_at   TIMESTAMPTZ,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_prebuilds_env ON prebuilds(environment_id, created_at DESC);
CREATE UNIQUE INDEX IF NOT EXISTS idx_prebuilds_current ON prebuilds(environment_id, provider, size_tier) WHERE is_current;

ALTER TABLE projects ADD COLUMN IF NOT EXISTS environment_id TEXT NOT NULL DEFAULT '';
ALTER TABLE projects ADD COLUMN IF NOT EXISTS repo_url TEXT NOT NULL DEFAULT '';
