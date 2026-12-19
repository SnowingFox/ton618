-- 063_git_host_tokens.sql: per-user sealed credentials for non-GitHub git hosts (GitLab.com and
-- self-hosted GitLab-compatible hosts) and project creator tracking so project-scoped git
-- operations (clone/fetch/push, MR list/create) can resolve the project creator's sealed token.
-- Every secret is sealed with grants.SecretBox (AES-256-GCM); plaintext tokens are never stored.

ALTER TABLE projects ADD COLUMN IF NOT EXISTS created_by_user_id TEXT NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS user_git_host_tokens (
    id                 TEXT PRIMARY KEY,
    user_id            TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    host               TEXT NOT NULL,              -- normalized lowercase host[:port], e.g. gitlab.com
    host_kind          TEXT NOT NULL DEFAULT 'gitlab', -- gitlab | git
    token_kind         TEXT NOT NULL DEFAULT 'pat',    -- pat | oauth
    account_login      TEXT NOT NULL DEFAULT '',
    account_email      TEXT NOT NULL DEFAULT '',
    git_username       TEXT NOT NULL DEFAULT '',   -- optional HTTPS basic-auth username (empty = oauth2)
    token_hint         TEXT NOT NULL DEFAULT '',   -- safe masked hint (never the secret)
    scopes             JSONB NOT NULL DEFAULT '[]'::jsonb,
    access_token_enc   BYTEA NOT NULL,
    refresh_token_enc  BYTEA,
    expires_at         TIMESTAMPTZ,
    last_verified_at   TIMESTAMPTZ,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (user_id, host)
);

CREATE INDEX IF NOT EXISTS idx_user_git_host_tokens_user ON user_git_host_tokens(user_id);
CREATE INDEX IF NOT EXISTS idx_user_git_host_tokens_host ON user_git_host_tokens(lower(host));
