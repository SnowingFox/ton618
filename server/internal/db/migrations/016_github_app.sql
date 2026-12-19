-- 016_github_app.sql: the platform GitHub App (one per server), GitHub sign-in (linked users,
-- their user-to-server tokens, browser sessions) and the app's installations. Every secret is
-- sealed with grants.SecretBox (AES-256-GCM); nothing here is ever returned by the API.

CREATE TABLE IF NOT EXISTS github_apps (
    id                 TEXT PRIMARY KEY,           -- always 'platform': one app per server
    app_id             BIGINT NOT NULL,
    slug               TEXT NOT NULL,
    name               TEXT NOT NULL DEFAULT '',
    owner_login        TEXT NOT NULL DEFAULT '',
    owner_type         TEXT NOT NULL DEFAULT '',   -- User|Organization
    html_url           TEXT NOT NULL DEFAULT '',
    client_id          TEXT NOT NULL DEFAULT '',
    client_secret_enc  BYTEA,
    webhook_secret_enc BYTEA,
    private_key_enc    BYTEA,
    permissions        JSONB NOT NULL DEFAULT '{}'::jsonb,
    base_url           TEXT NOT NULL DEFAULT '',   -- browser-facing galaxia URL the app's callbacks point at
    created_by         TEXT NOT NULL DEFAULT '',
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- A galaxia user signed in with GitHub (users.id stays the primary key; local-owner is linked
-- to the first GitHub user who signs in).
ALTER TABLE users ADD COLUMN IF NOT EXISTS github_id BIGINT;
ALTER TABLE users ADD COLUMN IF NOT EXISTS github_login TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX IF NOT EXISTS idx_users_github_id ON users(github_id) WHERE github_id IS NOT NULL;

-- The user-to-server token of a signed-in user (expiring: 8 h access, 6 months refresh).
CREATE TABLE IF NOT EXISTS user_github_tokens (
    user_id            TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    github_id          BIGINT NOT NULL,
    github_login       TEXT NOT NULL,
    access_token_enc   BYTEA NOT NULL,
    refresh_token_enc  BYTEA,
    expires_at         TIMESTAMPTZ,                -- NULL = the token doesn't expire
    refresh_expires_at TIMESTAMPTZ,
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Browser sessions (cookie galaxia_session). Only the sha256 of the token is stored.
CREATE TABLE IF NOT EXISTS sessions (
    id           TEXT PRIMARY KEY,
    user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    token_hash   TEXT NOT NULL UNIQUE,
    user_agent   TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_seen_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    expires_at   TIMESTAMPTZ NOT NULL,
    revoked_at   TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_sessions_user ON sessions(user_id);

-- Installations of the platform app, synced from users' tokens (GET /user/installations).
CREATE TABLE IF NOT EXISTS github_installations (
    installation_id      BIGINT PRIMARY KEY,
    workspace_id         TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    account_login        TEXT NOT NULL,
    account_id           BIGINT NOT NULL DEFAULT 0,
    account_type         TEXT NOT NULL DEFAULT '',  -- User|Organization
    repository_selection TEXT NOT NULL DEFAULT '',  -- all|selected
    repositories         JSONB NOT NULL DEFAULT '[]'::jsonb, -- full names when selected
    installed_by_user_id TEXT NOT NULL DEFAULT '',
    suspended_at         TIMESTAMPTZ,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_github_installations_account ON github_installations(workspace_id, lower(account_login));
-- Databases that applied an earlier draft of this migration (W14 checkpoint) lack base_url.
ALTER TABLE github_apps ADD COLUMN IF NOT EXISTS base_url TEXT NOT NULL DEFAULT '';
