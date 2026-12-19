-- 001_initial.sql: Initial normalized schema for galaxia (PostgreSQL 16/17)

CREATE TABLE IF NOT EXISTS workspaces (
    id          TEXT PRIMARY KEY,
    slug        TEXT NOT NULL UNIQUE,
    name        TEXT NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS users (
    id           TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    email        TEXT NOT NULL,
    name         TEXT NOT NULL,
    role         TEXT NOT NULL DEFAULT 'member',
    avatar_url   TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (workspace_id, email)
);
CREATE INDEX IF NOT EXISTS idx_users_workspace_id ON users(workspace_id);

CREATE TABLE IF NOT EXISTS nodes (
    id           TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    name         TEXT NOT NULL,
    hostname     TEXT NOT NULL DEFAULT '',
    os           TEXT NOT NULL DEFAULT '',
    arch         TEXT NOT NULL DEFAULT '',
    embedded     BOOLEAN NOT NULL DEFAULT FALSE,
    status       TEXT NOT NULL DEFAULT 'online',
    version      TEXT NOT NULL DEFAULT '',
    capabilities JSONB NOT NULL DEFAULT '[]'::jsonb,
    last_seen_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_nodes_workspace_id ON nodes(workspace_id);

CREATE TABLE IF NOT EXISTS execution_targets (
    id             TEXT PRIMARY KEY,
    workspace_id   TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    node_id        TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    name           TEXT NOT NULL,
    kind           TEXT NOT NULL, -- 'local' | 'ssh' | 'docker'
    status         TEXT NOT NULL DEFAULT 'unknown',
    default_cwd    TEXT NOT NULL DEFAULT '',
    ssh_config     JSONB,
    docker_config  JSONB,
    harnesses      JSONB NOT NULL DEFAULT '[]'::jsonb,
    env            JSONB NOT NULL DEFAULT '{}'::jsonb,
    error          TEXT NOT NULL DEFAULT '',
    is_default     BOOLEAN NOT NULL DEFAULT FALSE,
    last_probed_at TIMESTAMPTZ,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_execution_targets_workspace_id ON execution_targets(workspace_id);
CREATE INDEX IF NOT EXISTS idx_execution_targets_node_id ON execution_targets(node_id);

CREATE TABLE IF NOT EXISTS projects (
    id                TEXT PRIMARY KEY,
    workspace_id      TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    target_id         TEXT NOT NULL REFERENCES execution_targets(id) ON DELETE RESTRICT,
    name              TEXT NOT NULL,
    slug              TEXT NOT NULL DEFAULT '',
    description       TEXT NOT NULL DEFAULT '',
    cwd               TEXT NOT NULL,
    default_branch    TEXT NOT NULL DEFAULT '',
    default_harness   TEXT NOT NULL DEFAULT '',
    default_model_key TEXT NOT NULL DEFAULT '',
    default_route_id  TEXT NOT NULL DEFAULT '',
    setup_script      TEXT NOT NULL DEFAULT '',
    instructions      TEXT NOT NULL DEFAULT '',
    color             TEXT NOT NULL DEFAULT '',
    archived          BOOLEAN NOT NULL DEFAULT FALSE,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_projects_workspace_id ON projects(workspace_id);
CREATE INDEX IF NOT EXISTS idx_projects_target_id ON projects(target_id);

CREATE TABLE IF NOT EXISTS threads (
    id                 TEXT PRIMARY KEY,
    workspace_id       TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    project_id         TEXT REFERENCES projects(id) ON DELETE SET NULL,
    target_id          TEXT NOT NULL REFERENCES execution_targets(id) ON DELETE RESTRICT,
    created_by_user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
    cwd                TEXT NOT NULL DEFAULT '',
    branch             TEXT NOT NULL DEFAULT '',
    worktree_path      TEXT NOT NULL DEFAULT '',
    title              TEXT NOT NULL DEFAULT 'New Thread',
    harness            TEXT NOT NULL DEFAULT 'claude-code',
    model_key          TEXT NOT NULL DEFAULT '',
    route_id           TEXT NOT NULL DEFAULT '',
    effort             TEXT NOT NULL DEFAULT 'high',
    fast_mode          BOOLEAN NOT NULL DEFAULT FALSE,
    plan_mode          BOOLEAN NOT NULL DEFAULT FALSE,
    status             TEXT NOT NULL DEFAULT 'idle',
    harness_session_id TEXT NOT NULL DEFAULT '',
    last_turn_id       TEXT NOT NULL DEFAULT '',
    last_seq           BIGINT NOT NULL DEFAULT 0,
    last_usage         JSONB,
    total_cost_usd     DOUBLE PRECISION NOT NULL DEFAULT 0,
    message_count      INTEGER NOT NULL DEFAULT 0,
    pinned             BOOLEAN NOT NULL DEFAULT FALSE,
    archived           BOOLEAN NOT NULL DEFAULT FALSE,
    last_activity_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_threads_workspace_activity ON threads(workspace_id, last_activity_at DESC);
CREATE INDEX IF NOT EXISTS idx_threads_project_id ON threads(project_id);
CREATE INDEX IF NOT EXISTS idx_threads_target_id ON threads(target_id);

CREATE TABLE IF NOT EXISTS turns (
    id            TEXT PRIMARY KEY,
    thread_id     TEXT NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
    user_id       TEXT REFERENCES users(id) ON DELETE SET NULL,
    turn_index    INTEGER NOT NULL DEFAULT 0,
    user_message  TEXT NOT NULL DEFAULT '',
    attachments   JSONB NOT NULL DEFAULT '[]'::jsonb,
    harness       TEXT NOT NULL DEFAULT 'claude-code',
    model_key     TEXT NOT NULL DEFAULT '',
    route_id      TEXT NOT NULL DEFAULT '',
    effort        TEXT NOT NULL DEFAULT '',
    fast_mode     BOOLEAN NOT NULL DEFAULT FALSE,
    plan_mode     BOOLEAN NOT NULL DEFAULT FALSE,
    status        TEXT NOT NULL DEFAULT 'queued',
    error_code    TEXT NOT NULL DEFAULT '',
    error_message TEXT NOT NULL DEFAULT '',
    started_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    completed_at  TIMESTAMPTZ,
    duration_ms   BIGINT,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_turns_thread_created ON turns(thread_id, turn_index ASC, created_at ASC);

CREATE TABLE IF NOT EXISTS thread_blocks (
    id         TEXT PRIMARY KEY,
    thread_id  TEXT NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
    turn_id    TEXT REFERENCES turns(id) ON DELETE CASCADE,
    kind       TEXT NOT NULL,
    seq        BIGINT NOT NULL DEFAULT 0,
    payload    JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_thread_blocks_thread_seq ON thread_blocks(thread_id, seq ASC, created_at ASC);
CREATE INDEX IF NOT EXISTS idx_thread_blocks_turn_id ON thread_blocks(turn_id);

CREATE TABLE IF NOT EXISTS thread_events (
    id         BIGSERIAL PRIMARY KEY,
    thread_id  TEXT NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
    turn_id    TEXT REFERENCES turns(id) ON DELETE CASCADE,
    seq        BIGINT NOT NULL,
    event_type TEXT NOT NULL,
    payload    JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (thread_id, seq)
);
CREATE INDEX IF NOT EXISTS idx_thread_events_thread_seq ON thread_events(thread_id, seq ASC);

CREATE TABLE IF NOT EXISTS turn_usage (
    id                   TEXT PRIMARY KEY,
    turn_id              TEXT NOT NULL REFERENCES turns(id) ON DELETE CASCADE,
    thread_id            TEXT NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
    provider             TEXT NOT NULL DEFAULT '',
    model_key            TEXT NOT NULL DEFAULT '',
    input_tokens         BIGINT NOT NULL DEFAULT 0,
    output_tokens        BIGINT NOT NULL DEFAULT 0,
    cache_read_tokens    BIGINT NOT NULL DEFAULT 0,
    cache_write_tokens   BIGINT NOT NULL DEFAULT 0,
    reasoning_tokens     BIGINT NOT NULL DEFAULT 0,
    total_tokens         BIGINT NOT NULL DEFAULT 0,
    cost_usd             DOUBLE PRECISION NOT NULL DEFAULT 0,
    context_used_percent DOUBLE PRECISION,
    context_window       INTEGER,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_turn_usage_thread_id ON turn_usage(thread_id);
CREATE INDEX IF NOT EXISTS idx_turn_usage_turn_id ON turn_usage(turn_id);
CREATE INDEX IF NOT EXISTS idx_turn_usage_created_at ON turn_usage(created_at DESC);

CREATE TABLE IF NOT EXISTS subscription_quotas (
    id            TEXT PRIMARY KEY,
    workspace_id  TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    target_id     TEXT NOT NULL DEFAULT '',
    node_id       TEXT NOT NULL DEFAULT '',
    provider      TEXT NOT NULL,
    source        TEXT NOT NULL,
    auth_state    TEXT NOT NULL DEFAULT 'unknown',
    plan_tier     TEXT NOT NULL DEFAULT '',
    account_label TEXT NOT NULL DEFAULT '',
    balance       TEXT NOT NULL DEFAULT '',
    windows       JSONB NOT NULL DEFAULT '[]'::jsonb,
    probed_at     TIMESTAMPTZ,
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (workspace_id, target_id, provider, source, account_label)
);
CREATE INDEX IF NOT EXISTS idx_subscription_quotas_workspace_id ON subscription_quotas(workspace_id);

CREATE TABLE IF NOT EXISTS provider_configs (
    id           TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    name         TEXT NOT NULL,
    kind         TEXT NOT NULL,
    route_kind   TEXT NOT NULL DEFAULT 'byok',
    base_url     TEXT NOT NULL DEFAULT '',
    wire_api     TEXT NOT NULL DEFAULT '',
    api_key      TEXT NOT NULL DEFAULT '',
    api_key_hint TEXT NOT NULL DEFAULT '',
    headers      JSONB NOT NULL DEFAULT '{}'::jsonb,
    models       JSONB NOT NULL DEFAULT '[]'::jsonb,
    enabled      BOOLEAN NOT NULL DEFAULT TRUE,
    discovered   BOOLEAN NOT NULL DEFAULT FALSE,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_provider_configs_workspace_id ON provider_configs(workspace_id);

CREATE TABLE IF NOT EXISTS user_preferences (
    user_id           TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    workspace_id      TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    theme_mode        TEXT NOT NULL DEFAULT 'system',
    color_theme       TEXT NOT NULL DEFAULT 'default',
    code_font_size    INTEGER NOT NULL DEFAULT 13,
    diff_view         TEXT NOT NULL DEFAULT 'unified',
    diff_colors       TEXT NOT NULL DEFAULT 'red-green',
    bg_effect         TEXT NOT NULL DEFAULT 'none',
    enter_to_send     BOOLEAN NOT NULL DEFAULT TRUE,
    default_harness   TEXT NOT NULL DEFAULT 'claude-code',
    default_model_key TEXT NOT NULL DEFAULT '',
    default_route_id  TEXT NOT NULL DEFAULT '',
    default_effort    TEXT NOT NULL DEFAULT 'high',
    default_fast_mode BOOLEAN NOT NULL DEFAULT FALSE,
    model_grouping    TEXT NOT NULL DEFAULT 'route',
    favorites         JSONB NOT NULL DEFAULT '[]'::jsonb,
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_user_preferences_workspace_id ON user_preferences(workspace_id);

CREATE TABLE IF NOT EXISTS mcp_servers (
    id           TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    project_id   TEXT REFERENCES projects(id) ON DELETE CASCADE,
    name         TEXT NOT NULL,
    transport    TEXT NOT NULL DEFAULT 'stdio',
    scope        TEXT NOT NULL DEFAULT 'workspace',
    command      TEXT NOT NULL DEFAULT '',
    args         JSONB NOT NULL DEFAULT '[]'::jsonb,
    env          JSONB NOT NULL DEFAULT '{}'::jsonb,
    url          TEXT NOT NULL DEFAULT '',
    headers      JSONB NOT NULL DEFAULT '{}'::jsonb,
    enabled      BOOLEAN NOT NULL DEFAULT TRUE,
    status       TEXT NOT NULL DEFAULT 'unknown',
    last_error   TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_mcp_servers_workspace_id ON mcp_servers(workspace_id);
CREATE INDEX IF NOT EXISTS idx_mcp_servers_project_id ON mcp_servers(project_id);
