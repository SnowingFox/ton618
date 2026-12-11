-- 019_workspace_skills_and_mcp_owner.sql: shared & personal SKILL.md library
-- (imported from ~/.claude/skills, ~/.codex/skills, ~/.agents/skills and synced
-- automatically to cloud machines) + owner_user_id on mcp_servers.

CREATE TABLE IF NOT EXISTS workspace_skills (
    id            TEXT PRIMARY KEY,
    workspace_id  TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    owner_user_id TEXT NOT NULL DEFAULT '',
    scope         TEXT NOT NULL DEFAULT 'workspace' CHECK (scope IN ('personal', 'workspace')),
    name          TEXT NOT NULL,
    description   TEXT NOT NULL DEFAULT '',
    source        TEXT NOT NULL DEFAULT 'manual', -- claude-code | codex | agents | manual
    content       TEXT NOT NULL DEFAULT '',       -- SKILL.md markdown body
    files         JSONB NOT NULL DEFAULT '{}'::jsonb, -- optional extra relative files inside skill dir
    enabled       BOOLEAN NOT NULL DEFAULT TRUE,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (workspace_id, scope, owner_user_id, name)
);
CREATE INDEX IF NOT EXISTS idx_workspace_skills_ws ON workspace_skills (workspace_id, scope, owner_user_id);

ALTER TABLE mcp_servers ADD COLUMN IF NOT EXISTS owner_user_id TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_mcp_servers_ws_scope ON mcp_servers (workspace_id, scope, owner_user_id);
