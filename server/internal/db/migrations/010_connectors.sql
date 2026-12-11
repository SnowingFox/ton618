-- 010_connectors.sql:
-- Connectors route external conversations (Lark chats, GitHub issues/PRs) into a bot thread
-- (a Captain thread). Config holds kind-specific settings (including the Lark app secret, which the
-- API never returns); state holds runner cursors (GitHub poll `since` per repo).

CREATE TABLE IF NOT EXISTS connectors (
    id           TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    kind         TEXT NOT NULL CHECK (kind IN ('lark', 'github')),
    name         TEXT NOT NULL DEFAULT '',
    bot_id       TEXT NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
    config       JSONB NOT NULL DEFAULT '{}'::jsonb,
    state        JSONB NOT NULL DEFAULT '{}'::jsonb,
    enabled      BOOLEAN NOT NULL DEFAULT TRUE,
    status       TEXT NOT NULL DEFAULT 'stopped',
    last_error   TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_connectors_workspace ON connectors(workspace_id, created_at ASC);
CREATE INDEX IF NOT EXISTS idx_connectors_bot ON connectors(bot_id);

CREATE TABLE IF NOT EXISTS external_conversations (
    id           TEXT PRIMARY KEY,
    connector_id TEXT NOT NULL REFERENCES connectors(id) ON DELETE CASCADE,
    external_key TEXT NOT NULL,
    thread_id    TEXT REFERENCES threads(id) ON DELETE SET NULL,
    meta         JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (connector_id, external_key)
);

CREATE INDEX IF NOT EXISTS idx_external_conversations_updated ON external_conversations(updated_at DESC);

-- Inbound/outbound external message ids already handled, so redelivered Lark events and
-- re-polled GitHub comments are delivered to the bot at most once.
CREATE TABLE IF NOT EXISTS connector_messages (
    connector_id TEXT NOT NULL REFERENCES connectors(id) ON DELETE CASCADE,
    external_id  TEXT NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (connector_id, external_id)
);

CREATE INDEX IF NOT EXISTS idx_connector_messages_created ON connector_messages(created_at);
