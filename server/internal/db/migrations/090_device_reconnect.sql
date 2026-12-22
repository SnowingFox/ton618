-- 090_device_reconnect.sql: a computer that pairs again can keep its device id (TON-367).
-- Metadata-only columns; the previous binary ignores them.
-- proof_token_ids are the node_tokens rows whose secrets the computer presented when it asked to
-- pair (ids only, never the secrets). daemon_version is what that daemon reported: '' = a daemon
-- too old to send any proof, NULL = a pairing from before this column.
ALTER TABLE device_pairings ADD COLUMN IF NOT EXISTS proof_token_ids TEXT[] NOT NULL DEFAULT '{}';
ALTER TABLE device_pairings ADD COLUMN IF NOT EXISTS daemon_version TEXT;
ALTER TABLE device_pairings ADD COLUMN IF NOT EXISTS reconnected BOOLEAN NOT NULL DEFAULT FALSE;
-- The daemon version a device was added with (same meaning of '' and NULL).
ALTER TABLE nodes ADD COLUMN IF NOT EXISTS paired_daemon_version TEXT;
