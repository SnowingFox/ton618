-- 057_workspace_invite_links.sql (TON-197): invite people by link.
--
-- An admin creates a link (role, expiry, optional max uses), copies it, and can revoke it. The
-- link carries a random token. Lookups go by its sha256 (token_hash); the token itself is kept
-- only sealed with the server's secret key (token_enc, AAD = the link id) so an admin can copy
-- the link again, and is NULL when the server has no key. Expiry, max uses and revocation are
-- checked on the server when someone accepts.
CREATE TABLE IF NOT EXISTS workspace_invite_links (
    id                 TEXT PRIMARY KEY,
    workspace_id       TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    role               TEXT NOT NULL DEFAULT 'member' CHECK (role IN ('admin', 'member')),
    token_hash         TEXT NOT NULL UNIQUE,
    token_enc          BYTEA,
    created_by_user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    expires_at         TIMESTAMPTZ NOT NULL,
    max_uses           INTEGER CHECK (max_uses IS NULL OR max_uses > 0),
    use_count          INTEGER NOT NULL DEFAULT 0,
    revoked_at         TIMESTAMPTZ,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_workspace_invite_links_ws ON workspace_invite_links (workspace_id, created_at DESC);

-- Who joined through which link: one use per person per link (a second accept is a no-op).
CREATE TABLE IF NOT EXISTS workspace_invite_link_uses (
    link_id   TEXT NOT NULL REFERENCES workspace_invite_links(id) ON DELETE CASCADE,
    user_id   TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    joined_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (link_id, user_id)
);

-- A member an admin removed (TON-118). A link made before the removal does not let them back
-- in; a link made after it, or an email invitation to them, does. Leaving on your own leaves
-- no record. Re-joining clears it.
CREATE TABLE IF NOT EXISTS workspace_member_removals (
    workspace_id       TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id            TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    removed_by_user_id TEXT NOT NULL DEFAULT '',
    removed_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (workspace_id, user_id)
);
