-- 072_sandbox_previews.sql (TON-253): Agent-exposed HTML & live Cloud sandbox HTTP previews
-- served at /sandbox-preview/<id> with strict opaque-origin CSP isolation and owner-only Wake.

CREATE TABLE IF NOT EXISTS sandbox_previews (
    id            TEXT PRIMARY KEY,
    workspace_id  TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    thread_id     TEXT NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
    sandbox_id    TEXT NOT NULL DEFAULT '',
    owner_user_id TEXT NOT NULL DEFAULT '',
    kind          TEXT NOT NULL CHECK (kind IN ('port', 'html')),
    port          INT  NOT NULL DEFAULT 0,
    file_path     TEXT NOT NULL DEFAULT '',
    blob_key      TEXT NOT NULL DEFAULT '',
    size_bytes    BIGINT NOT NULL DEFAULT 0,
    title         TEXT NOT NULL DEFAULT '',
    visibility    TEXT NOT NULL DEFAULT 'link' CHECK (visibility IN ('private', 'workspace', 'link')),
    revoked_at    TIMESTAMPTZ,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_sandbox_previews_thread
    ON sandbox_previews (thread_id, created_at DESC)
    WHERE revoked_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_sandbox_previews_workspace
    ON sandbox_previews (workspace_id, created_at DESC)
    WHERE revoked_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_sandbox_previews_blob
    ON sandbox_previews (blob_key)
    WHERE blob_key <> '';
