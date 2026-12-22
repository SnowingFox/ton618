-- +migrate no-transaction
-- 101_cloud_thread_live_index.sql (TON-362): a thread has one sandbox. A spare row is not it (migration 100).
CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS idx_cloud_sandboxes_thread_live_not_spare ON cloud_sandboxes(thread_id)
    WHERE thread_id <> '' AND kind = 'thread' AND state NOT IN ('killed', 'failed') AND NOT spare;
DROP INDEX CONCURRENTLY IF EXISTS idx_cloud_sandboxes_thread_live;
