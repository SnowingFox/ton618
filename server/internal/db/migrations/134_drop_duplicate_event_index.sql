-- +migrate no-transaction
-- 134_drop_duplicate_event_index.sql (TON-562): the unique key of thread_events is an index on the same two columns,
-- thread_id and seq. This second one only made every write dearer, and the log larger.
DROP INDEX CONCURRENTLY IF EXISTS idx_thread_events_thread_seq;
