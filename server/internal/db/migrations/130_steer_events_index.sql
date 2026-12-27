-- +migrate no-transaction
-- 130_steer_events_index.sql (TON-540): the messages sent into a running turn. A few thousand rows of a log of many millions:
-- without this index PostgreSQL reads the whole log each time a chat is opened.
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_thread_events_steers ON thread_events (thread_id, turn_id, seq)
    WHERE event_type IN ('turn_steered', 'steer_cancelled');
