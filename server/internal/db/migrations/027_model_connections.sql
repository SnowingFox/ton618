-- 027_model_connections.sql:
-- Subscriptions a user signed in to on the web (Codex by OpenAI device code, Claude by a
-- `claude setup-token` token). A connection belongs to one user and is reused by every thread,
-- bot and crew that user runs. secret_enc holds the tokens sealed with grants.SecretBox
-- (AES-256-GCM, bound to the row id); the API never returns it.
CREATE TABLE IF NOT EXISTS model_connections (
    id            TEXT PRIMARY KEY,
    workspace_id  TEXT NOT NULL DEFAULT '',
    user_id       TEXT NOT NULL,
    provider      TEXT NOT NULL,
    label         TEXT NOT NULL DEFAULT '',
    account_label TEXT NOT NULL DEFAULT '',
    plan_type     TEXT NOT NULL DEFAULT '',
    status        TEXT NOT NULL DEFAULT 'connected',
    last_error    TEXT NOT NULL DEFAULT '',
    secret_enc    BYTEA NOT NULL,
    expires_at    TIMESTAMPTZ,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS model_connections_user_idx ON model_connections (user_id, provider, created_at);
