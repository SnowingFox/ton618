-- 084_device_setup_keys.sql: durable, atomically claimable single-use device setup keys (TON-334).
CREATE TABLE IF NOT EXISTS device_setup_keys (
    id              TEXT PRIMARY KEY,
    key_hash        TEXT NOT NULL UNIQUE,
    workspace_id    TEXT NOT NULL,
    user_id         TEXT NOT NULL,
    access          TEXT NOT NULL DEFAULT 'personal',
    member_user_ids JSONB NOT NULL DEFAULT '[]'::jsonb,
    admin           BOOLEAN NOT NULL DEFAULT FALSE,
    status          TEXT NOT NULL DEFAULT 'pending',
    node_id         TEXT NOT NULL DEFAULT '',
    expires_at      TIMESTAMPTZ NOT NULL,
    used_at         TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_device_setup_keys_expires_at
    ON device_setup_keys (expires_at);
