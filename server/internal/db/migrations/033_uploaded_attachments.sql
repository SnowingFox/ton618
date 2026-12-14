-- Uploaded composer attachments backed by blobstore (TON-85).
-- Tracks workspace/user ownership and orphan TTL so large files stream straight
-- to disk without Base64 JSON bloat and unattached uploads expire automatically.
CREATE TABLE IF NOT EXISTS uploaded_attachments (
    id           TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL,
    user_id      TEXT NOT NULL DEFAULT '',
    blob_key     TEXT NOT NULL,
    filename     TEXT NOT NULL,
    mime_type    TEXT NOT NULL DEFAULT 'application/octet-stream',
    size_bytes   BIGINT NOT NULL DEFAULT 0,
    sha256       TEXT NOT NULL DEFAULT '',
    thread_id    TEXT,
    attached_at  TIMESTAMPTZ,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_uploaded_attachments_workspace
    ON uploaded_attachments (workspace_id, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_uploaded_attachments_thread
    ON uploaded_attachments (thread_id)
    WHERE thread_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_uploaded_attachments_orphans
    ON uploaded_attachments (created_at)
    WHERE attached_at IS NULL;
