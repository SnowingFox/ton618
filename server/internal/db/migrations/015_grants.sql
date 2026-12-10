-- 015_grants.sql: connector-agnostic credentials and permission grants. Credentials never
-- leave the control plane; machines get short-lived material through the CredentialBroker.

CREATE TABLE IF NOT EXISTS connector_accounts (
    id            TEXT PRIMARY KEY,
    workspace_id  TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    connector     TEXT NOT NULL,              -- grants.ConnectorID: github|lark|...
    account_label TEXT NOT NULL DEFAULT '',   -- github login, lark tenant
    source        TEXT NOT NULL DEFAULT '',   -- gh_cli|oauth|app|token
    owner_user_id TEXT NOT NULL DEFAULT '',
    status        TEXT NOT NULL DEFAULT 'connected', -- connected|needs_reconnect|disabled
    scopes        JSONB NOT NULL DEFAULT '[]'::jsonb, -- upstream scopes the credential carries
    secret_enc    BYTEA,                      -- optional stored secret (AES-GCM; nil for gh_cli)
    metadata      JSONB NOT NULL DEFAULT '{}'::jsonb,
    last_checked_at TIMESTAMPTZ,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (workspace_id, connector, account_label)
);

CREATE TABLE IF NOT EXISTS permission_grants (
    id             TEXT PRIMARY KEY,
    workspace_id   TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    connector      TEXT NOT NULL,
    account_id     TEXT REFERENCES connector_accounts(id) ON DELETE CASCADE,
    principal_type TEXT NOT NULL,             -- workspace|user|project|machine|thread|api_key
    principal_id   TEXT NOT NULL DEFAULT '*',
    resource       TEXT NOT NULL DEFAULT '*', -- e.g. 'repo:owner/name', 'repo:owner/*', '*'
    actions        JSONB NOT NULL DEFAULT '[]'::jsonb, -- grants.Action: read|write|admin
    expires_at     TIMESTAMPTZ,
    created_by     TEXT NOT NULL DEFAULT '',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_permission_grants_lookup ON permission_grants(workspace_id, connector, principal_type, principal_id);
