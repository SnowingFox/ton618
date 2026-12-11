-- 018_product_auth_isolation.sql: multi-workspace membership & invitations, multi-provider
-- identities (GitHub / Google / Email OTP), private thread visibility, owner-scoped personal
-- provider configs & desktop device enrollment, composite workspace-scoped GitHub installations,
-- and Stripe-ready billing metadata.

-- 1. Workspaces: personal vs team kind, default thread visibility, credits fallback policy.
ALTER TABLE workspaces ADD COLUMN IF NOT EXISTS kind TEXT NOT NULL DEFAULT 'personal'
    CHECK (kind IN ('personal', 'team'));
ALTER TABLE workspaces ADD COLUMN IF NOT EXISTS default_thread_visibility TEXT NOT NULL DEFAULT 'workspace'
    CHECK (default_thread_visibility IN ('workspace', 'private'));
ALTER TABLE workspaces ADD COLUMN IF NOT EXISTS allow_private_threads BOOLEAN NOT NULL DEFAULT TRUE;
ALTER TABLE workspaces ADD COLUMN IF NOT EXISTS credits_fallback TEXT NOT NULL DEFAULT 'ask_before_credits'
    CHECK (credits_fallback IN ('ask_before_credits', 'auto_credits', 'block'));

-- 2. Users: onboarding completion, default workspace, verified email, global email uniqueness.
ALTER TABLE users ADD COLUMN IF NOT EXISTS onboarded_at TIMESTAMPTZ;
ALTER TABLE users ADD COLUMN IF NOT EXISTS default_workspace_id TEXT REFERENCES workspaces(id) ON DELETE SET NULL;
ALTER TABLE users ADD COLUMN IF NOT EXISTS email_verified_at TIMESTAMPTZ;

UPDATE users SET default_workspace_id = workspace_id WHERE default_workspace_id IS NULL;
UPDATE users SET onboarded_at = NOW() WHERE id = 'local-owner' AND onboarded_at IS NULL;

ALTER TABLE users DROP CONSTRAINT IF EXISTS users_workspace_id_email_key;
CREATE UNIQUE INDEX IF NOT EXISTS idx_users_email_lower ON users (lower(email)) WHERE email <> '';

-- 3. Multi-workspace RBAC membership (many-to-many).
CREATE TABLE IF NOT EXISTS workspace_members (
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role         TEXT NOT NULL DEFAULT 'member' CHECK (role IN ('owner', 'admin', 'member')),
    joined_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (workspace_id, user_id)
);
CREATE INDEX IF NOT EXISTS idx_workspace_members_user ON workspace_members(user_id);

INSERT INTO workspace_members (workspace_id, user_id, role, joined_at)
SELECT workspace_id, id,
    CASE WHEN role IN ('owner', 'admin', 'member') THEN role ELSE 'member' END,
    created_at
FROM users
ON CONFLICT (workspace_id, user_id) DO NOTHING;

-- 4. Workspace invitations (email invites with 7-day expiry).
CREATE TABLE IF NOT EXISTS workspace_invitations (
    id                 TEXT PRIMARY KEY,
    workspace_id       TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    email              TEXT NOT NULL,
    role               TEXT NOT NULL DEFAULT 'member' CHECK (role IN ('admin', 'member')),
    invited_by_user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    token_hash         TEXT NOT NULL UNIQUE,
    expires_at         TIMESTAMPTZ NOT NULL,
    accepted_at        TIMESTAMPTZ,
    revoked_at         TIMESTAMPTZ,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_workspace_invitations_ws ON workspace_invitations(workspace_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_workspace_invitations_email_pending
    ON workspace_invitations (lower(email))
    WHERE accepted_at IS NULL AND revoked_at IS NULL;

-- 5. Normalized external identities (GitHub, Google, Email).
CREATE TABLE IF NOT EXISTS user_identities (
    id               TEXT PRIMARY KEY,
    user_id          TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    provider         TEXT NOT NULL CHECK (provider IN ('github', 'google', 'email')),
    provider_user_id TEXT NOT NULL,
    email            TEXT NOT NULL DEFAULT '',
    profile          JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (provider, provider_user_id)
);
CREATE INDEX IF NOT EXISTS idx_user_identities_user ON user_identities(user_id);

INSERT INTO user_identities (id, user_id, provider, provider_user_id, email, profile, created_at, updated_at)
SELECT 'id-gh-' || id, id, 'github', github_id::text, email,
    jsonb_build_object('login', github_login, 'name', name, 'avatarUrl', avatar_url),
    created_at, updated_at
FROM users
WHERE github_id IS NOT NULL
ON CONFLICT (provider, provider_user_id) DO NOTHING;

-- 6. Email 6-digit OTP verification codes (SHA-256 hash stored, attempt-capped).
CREATE TABLE IF NOT EXISTS email_verification_codes (
    id           TEXT PRIMARY KEY,
    email        TEXT NOT NULL,
    purpose      TEXT NOT NULL DEFAULT 'signin' CHECK (purpose IN ('signin', 'verify', 'cli')),
    code_hash    TEXT NOT NULL,
    attempts     INTEGER NOT NULL DEFAULT 0,
    max_attempts INTEGER NOT NULL DEFAULT 5,
    expires_at   TIMESTAMPTZ NOT NULL,
    consumed_at  TIMESTAMPTZ,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_email_codes_lookup
    ON email_verification_codes (lower(email), purpose, created_at DESC)
    WHERE consumed_at IS NULL;

-- 7. Sessions: stable sid for CSRF binding, active workspace switching, client kind.
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS sid TEXT NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS active_workspace_id TEXT REFERENCES workspaces(id) ON DELETE SET NULL;
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS client_kind TEXT NOT NULL DEFAULT 'web'
    CHECK (client_kind IN ('web', 'desktop', 'cli'));

UPDATE sessions SET sid = id WHERE sid = '';
UPDATE sessions SET active_workspace_id = workspace_id WHERE active_workspace_id IS NULL;

-- 8. Threads: private vs workspace visibility (private threads are strictly owner-only).
ALTER TABLE threads ADD COLUMN IF NOT EXISTS visibility TEXT NOT NULL DEFAULT 'workspace'
    CHECK (visibility IN ('workspace', 'private'));
CREATE INDEX IF NOT EXISTS idx_threads_ws_vis_owner
    ON threads (workspace_id, visibility, created_by_user_id, last_activity_at DESC);

-- 9. Provider configs: personal (owner-only) vs workspace scope.
ALTER TABLE provider_configs ADD COLUMN IF NOT EXISTS owner_user_id TEXT NOT NULL DEFAULT '';
ALTER TABLE provider_configs ADD COLUMN IF NOT EXISTS scope TEXT NOT NULL DEFAULT 'workspace'
    CHECK (scope IN ('personal', 'workspace'));
CREATE INDEX IF NOT EXISTS idx_provider_configs_ws_scope
    ON provider_configs (workspace_id, scope, owner_user_id);

-- 10. Nodes: desktop auto-enrollment fingerprint for idempotent device registration.
ALTER TABLE nodes ADD COLUMN IF NOT EXISTS fingerprint TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX IF NOT EXISTS idx_nodes_enroll_fp
    ON nodes (workspace_id, owner_user_id, fingerprint)
    WHERE fingerprint <> '' AND revoked_at IS NULL;

-- 11. GitHub installations: composite primary key (workspace_id, installation_id).
DO $$
BEGIN
    IF EXISTS (
        SELECT 1
        FROM pg_constraint c
        JOIN pg_class t ON t.oid = c.conrelid
        WHERE t.relname = 'github_installations'
          AND c.contype = 'p'
          AND array_length(c.conkey, 1) = 1
    ) THEN
        ALTER TABLE github_installations DROP CONSTRAINT github_installations_pkey;
        ALTER TABLE github_installations ADD PRIMARY KEY (workspace_id, installation_id);
    END IF;
END $$;

-- 12. Billing accounts: Stripe customer/subscription metadata & billing interval.
ALTER TABLE billing_accounts ADD COLUMN IF NOT EXISTS stripe_customer_id TEXT NOT NULL DEFAULT '';
ALTER TABLE billing_accounts ADD COLUMN IF NOT EXISTS stripe_subscription_id TEXT NOT NULL DEFAULT '';
ALTER TABLE billing_accounts ADD COLUMN IF NOT EXISTS stripe_price_id TEXT NOT NULL DEFAULT '';
ALTER TABLE billing_accounts ADD COLUMN IF NOT EXISTS billing_interval TEXT NOT NULL DEFAULT 'monthly'
    CHECK (billing_interval IN ('monthly', 'annual'));
CREATE UNIQUE INDEX IF NOT EXISTS idx_billing_accounts_stripe_customer
    ON billing_accounts (stripe_customer_id)
    WHERE stripe_customer_id <> '';

