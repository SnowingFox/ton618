-- +migrate no-transaction
-- 152_message_delivery_index.sql (TON-635): the messages of a thread that no agent has yet. As a rule that of its running turn.
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_turns_pending_delivery ON turns (thread_id, turn_index) WHERE delivery = 'pending';
