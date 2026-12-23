-- 109_sandbox_token_process.sql (TON-436): a sandbox's node token belongs to one agent process, the first that connects
-- with it. bound_to is the hash of that process's id, bind_until the end of the time in which one may take it, and
-- contested_at when another process came with the same token in that time. All NULL for tokens from before: their next
-- connection decides, whenever it comes. Older binaries never read them.
ALTER TABLE node_tokens
    ADD COLUMN IF NOT EXISTS bound_to TEXT,
    ADD COLUMN IF NOT EXISTS bind_until TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS contested_at TIMESTAMPTZ;
