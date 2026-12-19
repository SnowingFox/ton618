-- 062_cloud_local_sync.sql (TON-213): carry local work into cloud sandboxes and changes back.
--
-- cloud_sync_uploads: 16 MB resumable upload sessions for folder copies, git bundle overlays,
--   and sandbox change sets. Incomplete uploads resume by (workspace, project, folder, user,
--   kind, manifest_hash, total_bytes, part_size).
-- cloud_folder_copies: latest retained archive per (workspace, project, folder, owner) for
--   7 days (default), enabling offline-device cloud starts and unchanged-folder dedupe.
-- cloud_thread_sync: per-thread explicit handoff intent (device -> cloud), active folder
--   baseline, git-imported guard (prevents unapproved auto-pushes), and latest sandbox
--   change set for Continue on device / Download changes.

CREATE TABLE IF NOT EXISTS cloud_sync_uploads (
    id              TEXT PRIMARY KEY,
    workspace_id    TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    project_id      TEXT REFERENCES projects(id) ON DELETE CASCADE,
    thread_id       TEXT REFERENCES threads(id) ON DELETE CASCADE,
    user_id         TEXT NOT NULL DEFAULT '',
    kind            TEXT NOT NULL,                          -- 'folder' | 'git' | 'changes'
    folder_key      TEXT NOT NULL DEFAULT '',
    manifest_hash   TEXT NOT NULL DEFAULT '',
    part_size       BIGINT NOT NULL,
    total_bytes     BIGINT NOT NULL DEFAULT 0,
    part_count      INTEGER NOT NULL DEFAULT 1,
    parts           JSONB NOT NULL DEFAULT '[]'::jsonb,
    status          TEXT NOT NULL DEFAULT 'uploading',      -- 'uploading' | 'complete' | 'failed'
    blob_key        TEXT NOT NULL DEFAULT '',
    archive_sha256  TEXT NOT NULL DEFAULT '',
    summary         JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    expires_at      TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS cloud_sync_uploads_resume_idx
    ON cloud_sync_uploads (workspace_id, COALESCE(project_id, ''), folder_key, user_id, kind, manifest_hash)
    WHERE status = 'uploading';
CREATE INDEX IF NOT EXISTS cloud_sync_uploads_expires_idx
    ON cloud_sync_uploads (expires_at);

CREATE TABLE IF NOT EXISTS cloud_folder_copies (
    id                  TEXT PRIMARY KEY,
    workspace_id        TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    project_id          TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    folder_key          TEXT NOT NULL,
    folder_name         TEXT NOT NULL DEFAULT '',
    owner_user_id       TEXT NOT NULL DEFAULT '',
    thread_id           TEXT REFERENCES threads(id) ON DELETE SET NULL,
    source_target_id    TEXT NOT NULL DEFAULT '',
    source_device_name  TEXT NOT NULL DEFAULT '',
    source_path         TEXT NOT NULL DEFAULT '',
    manifest_hash       TEXT NOT NULL DEFAULT '',
    blob_key            TEXT NOT NULL,
    archive_sha256      TEXT NOT NULL DEFAULT '',
    archive_bytes       BIGINT NOT NULL DEFAULT 0,
    summary             JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_used_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    expires_at          TIMESTAMPTZ NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS cloud_folder_copies_scope_uidx
    ON cloud_folder_copies (workspace_id, project_id, folder_key, owner_user_id);
CREATE INDEX IF NOT EXISTS cloud_folder_copies_expires_idx
    ON cloud_folder_copies (expires_at);

CREATE TABLE IF NOT EXISTS cloud_thread_sync (
    thread_id                   TEXT PRIMARY KEY REFERENCES threads(id) ON DELETE CASCADE,
    workspace_id                TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    project_id                  TEXT REFERENCES projects(id) ON DELETE SET NULL,
    mode                        TEXT NOT NULL DEFAULT '',           -- '' | 'folder' | 'git_overlay'
    git_imported                BOOLEAN NOT NULL DEFAULT FALSE,
    handoff_pending             BOOLEAN NOT NULL DEFAULT FALSE,
    handoff_requested_by        TEXT NOT NULL DEFAULT '',
    handoff_source_target_id    TEXT NOT NULL DEFAULT '',
    handoff_source_device_name  TEXT NOT NULL DEFAULT '',
    handoff_source_path         TEXT NOT NULL DEFAULT '',
    handoff_source_branch       TEXT NOT NULL DEFAULT '',
    handoff_blob_key            TEXT NOT NULL DEFAULT '',
    handoff_sha256              TEXT NOT NULL DEFAULT '',
    handoff_summary             JSONB NOT NULL DEFAULT '{}'::jsonb,
    handoff_at                  TIMESTAMPTZ,
    folder_copy_id              TEXT NOT NULL DEFAULT '',
    folder_name                 TEXT NOT NULL DEFAULT '',
    base_blob_key               TEXT NOT NULL DEFAULT '',
    base_sha256                 TEXT NOT NULL DEFAULT '',
    base_summary                JSONB NOT NULL DEFAULT '{}'::jsonb,
    base_uploaded_at            TIMESTAMPTZ,
    base_source_target_id       TEXT NOT NULL DEFAULT '',
    base_source_device_name     TEXT NOT NULL DEFAULT '',
    base_source_path            TEXT NOT NULL DEFAULT '',
    changeset_blob_key          TEXT NOT NULL DEFAULT '',
    changeset_sha256            TEXT NOT NULL DEFAULT '',
    changeset_bytes             BIGINT NOT NULL DEFAULT 0,
    changeset_summary           JSONB NOT NULL DEFAULT '{}'::jsonb,
    changeset_at                TIMESTAMPTZ,
    changeset_applied_at        TIMESTAMPTZ,
    changeset_apply_result      JSONB NOT NULL DEFAULT '{}'::jsonb,
    pending_return_target_id    TEXT NOT NULL DEFAULT '',
    updated_at                  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    expires_at                  TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS cloud_thread_sync_expires_idx
    ON cloud_thread_sync (expires_at)
    WHERE expires_at IS NOT NULL;
