-- +migrate no-transaction
-- 139_connector_managed_agents.sql (TON-605):
-- Decouple external chat connectors (Lark/Feishu, etc.) from regular sidebar Captains by introducing
-- dedicated managed connector agents (threads.captain_kind = 'connector').
--
-- 1. Partial index for fast workspace-scoped lookup of managed connector agents.
-- 2. Retire legacy bot-scoped connectors bound to regular captains (captain_kind = '').
--    Deleting those connector rows cascades only connector metadata (external_conversations,
--    external_conversation_messages, chat_answers, connector_messages, connector_identities,
--    connector_bind_tokens, chat_bindings); historical threads, turns, events, and issues
--    (issues.origin_conversation_id ON DELETE SET NULL) remain intact.
--    Workspace-level Workstreams Lark bots (scope = 'workstreams') and connectors already bound
--    to managed connector agents (captain_kind = 'connector') are untouched.

CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_threads_connector_agents
    ON threads (workspace_id)
    WHERE captain_kind = 'connector';

DELETE FROM connectors c
USING threads t
WHERE c.bot_id = t.id
  AND c.scope = 'bot'
  AND t.captain_kind = '';
