-- 090_device_reconnect.sql: a computer that pairs again can keep its device id (TON-367).
-- Metadata-only columns; the previous binary ignores them.
-- proof_token_ids are the node_tokens rows whose secrets the computer presented when it asked to
-- pair (ids only, never the secrets). device_proof is whether that daemon announced that it can
-- prove an earlier pairing: FALSE = too old to, NULL = a pairing from before this column.
ALTER TABLE device_pairings ADD COLUMN IF NOT EXISTS proof_token_ids TEXT[] NOT NULL DEFAULT '{}';
ALTER TABLE device_pairings ADD COLUMN IF NOT EXISTS device_proof BOOLEAN;
ALTER TABLE device_pairings ADD COLUMN IF NOT EXISTS reconnected BOOLEAN NOT NULL DEFAULT FALSE;
-- The same for the daemon a device was added with.
ALTER TABLE nodes ADD COLUMN IF NOT EXISTS paired_with_proof BOOLEAN;
