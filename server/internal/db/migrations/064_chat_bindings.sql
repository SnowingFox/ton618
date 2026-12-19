-- 064_chat_bindings.sql (TON-229): a Workstream binds at most ONE external chat group.
--
-- UNIQUE (thread_id) enforces the product rule at the database level: one workstream binds at
-- most one Lark (or future Slack) group.
-- UNIQUE (connector_id, external_chat_id) ensures one connector's group never maps to two
-- different workstreams.
CREATE TABLE IF NOT EXISTS chat_bindings (
    id                 TEXT PRIMARY KEY,
    workspace_id       TEXT NOT NULL,
    thread_id          TEXT NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
    connector_id       TEXT NOT NULL REFERENCES connectors(id) ON DELETE CASCADE,
    provider           TEXT NOT NULL,
    external_chat_id   TEXT NOT NULL,
    external_chat_name TEXT NOT NULL DEFAULT '',
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (thread_id),
    UNIQUE (connector_id, external_chat_id)
);

CREATE INDEX IF NOT EXISTS idx_chat_bindings_connector ON chat_bindings (connector_id);
CREATE INDEX IF NOT EXISTS idx_chat_bindings_workspace ON chat_bindings (workspace_id);
