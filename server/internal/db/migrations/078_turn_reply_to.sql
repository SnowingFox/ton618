-- 078_turn_reply_to.sql (TON-316): Structured reply reference on turns and queued workstream messages.
-- Additive nullable JSONB columns only (metadata-only expand in PostgreSQL 11+, zero-downtime safe).
ALTER TABLE turns ADD COLUMN IF NOT EXISTS reply_to JSONB;
ALTER TABLE thread_queued_messages ADD COLUMN IF NOT EXISTS reply_to JSONB;
