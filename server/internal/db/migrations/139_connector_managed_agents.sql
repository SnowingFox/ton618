-- 139_connector_managed_agents.sql (TON-605):
-- Decouple external chat connectors (Lark/Feishu, etc.) from regular sidebar Captains by introducing
-- dedicated managed connector agents (threads.captain_kind = 'connector').
--
-- 1. Allow external_conversations.connector_id to become NULL and record archived_bot_id so legacy
--    regular-captain conversation logs (including messages logged while paused, which have no turn)
--    remain preserved under their original captain's audience instead of being cascade-deleted when
--    their legacy connector binding is retired.
-- 2. Retire legacy bot-scoped connectors bound to regular captains (captain_kind = '').
--    Workspace-level Workstreams Lark bots (scope = 'workstreams') and connectors already bound
--    to managed connector agents (captain_kind = 'connector') are untouched.
--
-- Concurrent indexes for threads(workspace_id) WHERE captain_kind = 'connector' and
-- external_conversations(archived_bot_id) are created in 140_connector_managed_agents_indexes.sql.

ALTER TABLE external_conversations
    ALTER COLUMN connector_id DROP NOT NULL;

ALTER TABLE external_conversations
    ADD COLUMN IF NOT EXISTS archived_bot_id TEXT REFERENCES threads(id) ON DELETE CASCADE;

UPDATE external_conversations e
SET archived_bot_id = c.bot_id,
    connector_id = NULL
FROM connectors c
JOIN threads t ON t.id = c.bot_id
WHERE e.connector_id = c.id
  AND c.scope = 'bot'
  AND t.captain_kind = '';

DELETE FROM connectors c
USING threads t
WHERE c.bot_id = t.id
  AND c.scope = 'bot'
  AND t.captain_kind = '';
