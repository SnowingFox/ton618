-- 064_captain_drive.sql: Captain Drive (TON-222) — workspace-scoped, captain-owned shared artifact
-- storage backed by the storage provider (local / R2 / S3). Path-addressed, versioned, and
-- content-addressed by sha256 so images and reports survive stateless cloud sandbox reclaim.
-- Additive and idempotent.

ALTER TABLE workspaces ADD COLUMN IF NOT EXISTS drive_quota_bytes BIGINT;

CREATE TABLE IF NOT EXISTS drive_entries (
    id                  TEXT PRIMARY KEY,
    workspace_id        TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    -- Future-proof scope ('captain' in v1; later org / personal / project).
    scope               TEXT NOT NULL DEFAULT 'captain',
    captain_id          TEXT NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
    -- Canonical slash-separated relative path without leading or trailing slash (e.g. "renders/home.png").
    path                TEXT NOT NULL,
    -- Parent folder path ("" at root, "renders" for "renders/home.png").
    parent_path         TEXT NOT NULL DEFAULT '',
    name                TEXT NOT NULL,
    -- 'file' | 'folder'
    kind                TEXT NOT NULL DEFAULT 'file',
    -- Current version metadata (empty / 0 for folders).
    sha256              TEXT NOT NULL DEFAULT '',
    blob_key            TEXT NOT NULL DEFAULT '',
    size_bytes          BIGINT NOT NULL DEFAULT 0,
    mime_type           TEXT NOT NULL DEFAULT '',
    version             INTEGER NOT NULL DEFAULT 1,
    -- Author provenance (derived from auth on the server, never client-spoofed).
    author_kind         TEXT NOT NULL DEFAULT 'user', -- 'user' | 'agent' | 'system'
    author_id           TEXT NOT NULL DEFAULT '',
    author_name         TEXT NOT NULL DEFAULT '',
    thread_id           TEXT NOT NULL DEFAULT '',
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (captain_id, path)
);

CREATE INDEX IF NOT EXISTS idx_drive_entries_captain_parent
    ON drive_entries (captain_id, parent_path, kind, name);

CREATE INDEX IF NOT EXISTS idx_drive_entries_captain_updated
    ON drive_entries (captain_id, updated_at DESC);

CREATE INDEX IF NOT EXISTS idx_drive_entries_workspace_kind
    ON drive_entries (workspace_id, kind);

CREATE INDEX IF NOT EXISTS idx_drive_entries_blob_key
    ON drive_entries (blob_key)
    WHERE blob_key <> '';

CREATE TABLE IF NOT EXISTS drive_entry_versions (
    id                  TEXT PRIMARY KEY,
    entry_id            TEXT NOT NULL REFERENCES drive_entries(id) ON DELETE CASCADE,
    workspace_id        TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    captain_id          TEXT NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
    version             INTEGER NOT NULL,
    sha256              TEXT NOT NULL,
    blob_key            TEXT NOT NULL,
    size_bytes          BIGINT NOT NULL DEFAULT 0,
    mime_type           TEXT NOT NULL DEFAULT '',
    author_kind         TEXT NOT NULL DEFAULT 'user',
    author_id           TEXT NOT NULL DEFAULT '',
    author_name         TEXT NOT NULL DEFAULT '',
    thread_id           TEXT NOT NULL DEFAULT '',
    note                TEXT NOT NULL DEFAULT '',
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (entry_id, version)
);

CREATE INDEX IF NOT EXISTS idx_drive_versions_entry
    ON drive_entry_versions (entry_id, version DESC);

CREATE INDEX IF NOT EXISTS idx_drive_versions_workspace_sha
    ON drive_entry_versions (workspace_id, sha256);

CREATE INDEX IF NOT EXISTS idx_drive_versions_blob_key
    ON drive_entry_versions (blob_key);
