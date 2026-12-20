-- 071_captain_memory.sql (TON-245): Per-captain and per-workstream structured Memory store.
-- Durable in Postgres across Cloud sandbox reclaims; legacy MEMORY.md is imported idempotently on
-- first read and kept as a best-effort mirror.
-- Note: migrations 068 and 069 are reserved by PR #184; 070 is reserved by PR #186.

CREATE TABLE IF NOT EXISTS captain_memories (
    id                 TEXT PRIMARY KEY,
    workspace_id       TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    captain_id         TEXT NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
    kind               TEXT NOT NULL DEFAULT 'fact'
                       CHECK (kind IN ('decision', 'convention', 'preference', 'learning', 'fact')),
    text               TEXT NOT NULL,
    detail             TEXT NOT NULL DEFAULT '',
    source             TEXT NOT NULL DEFAULT 'person'
                       CHECK (source IN ('person', 'agent', 'import')),
    source_thread_id   TEXT NOT NULL DEFAULT '',
    author_user_id     TEXT NOT NULL DEFAULT '',
    author_name        TEXT NOT NULL DEFAULT '',
    pinned             BOOLEAN NOT NULL DEFAULT FALSE,
    archived           BOOLEAN NOT NULL DEFAULT FALSE,
    import_fingerprint TEXT NOT NULL DEFAULT '',
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_captain_memories_captain_active
    ON captain_memories (captain_id, archived, pinned DESC, updated_at DESC);

CREATE INDEX IF NOT EXISTS idx_captain_memories_captain_kind
    ON captain_memories (captain_id, kind, archived, pinned DESC, updated_at DESC);

CREATE UNIQUE INDEX IF NOT EXISTS idx_captain_memories_import_fp
    ON captain_memories (captain_id, import_fingerprint)
    WHERE import_fingerprint <> '';

CREATE TABLE IF NOT EXISTS captain_memory_import_state (
    captain_id  TEXT PRIMARY KEY REFERENCES threads(id) ON DELETE CASCADE,
    imported_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    source_hash TEXT NOT NULL DEFAULT ''
);
