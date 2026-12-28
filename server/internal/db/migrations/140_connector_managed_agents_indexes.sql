-- +migrate no-transaction
-- 140_connector_managed_agents_indexes.sql (TON-605):
-- Concurrent indexes paired with 139_connector_managed_agents.sql:
-- 1. Partial index for fast workspace-scoped lookup of managed connector agents.
-- 2. Full leading index for external_conversations(archived_bot_id) FK cascade (TON-590).

CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_threads_connector_agents
    ON threads (workspace_id)
    WHERE captain_kind = 'connector';

CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_external_conversations_archived_bot_id
    ON external_conversations (archived_bot_id);
