-- 054_password_accounts.sql (TON-189): username + password sign-in, a testing convenience.
--
-- Only used when the server runs with GALAXIA_PASSWORD_SIGNIN=1 (off by default, off on the
-- public hosted server). Accounts are created by whoever runs the server
-- (`galaxia-server password-user create`); there is no self sign-up. The hash is an argon2id
-- PHC string; the plain password is never stored or logged. disabled_at stops sign-in without
-- deleting the user or their data.
CREATE TABLE IF NOT EXISTS password_accounts (
    user_id             TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    username            TEXT NOT NULL,
    password_hash       TEXT NOT NULL,
    disabled_at         TIMESTAMPTZ,
    password_changed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_password_accounts_username ON password_accounts (lower(username));
