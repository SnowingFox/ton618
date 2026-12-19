-- 031_integration_threads.sql: integration conversations run off the captain's main thread (TON-75).
--
-- Inbound Lark messages used to land in the captain's own (main) conversation. Now each external
-- conversation (one per Lark DM chat, per group chat, or per topic) runs in its own thread that
-- the captain owns:
--
--   * threads.integration_bot_id names the captain an integration thread belongs to. Such a thread
--     is not a captain and not crew: its turns run AS the captain (same SOUL/MEMORY/CREW, same
--     crew powers) but in a separate session, so the main chat stays clean.
--   * threads.origin_thread_id records which thread started a crew thread, so a crew thread that
--     an integration thread started reports back there instead of into the main chat.
--   * external_conversations gets a display name, mute/pause switches, a read mark and
--     legacy_thread_id: where the conversation's earlier history lives (the captain's main thread
--     for conversations that predate this migration).
--   * issues.origin_conversation_id: the conversation an issue was opened from (/issue).
--   * external_conversation_messages: a compact log of what was said (in and out), for the
--     Integrations view.

ALTER TABLE threads ADD COLUMN IF NOT EXISTS integration_bot_id TEXT REFERENCES threads(id) ON DELETE CASCADE;
ALTER TABLE threads ADD COLUMN IF NOT EXISTS origin_thread_id TEXT REFERENCES threads(id) ON DELETE SET NULL;
CREATE INDEX IF NOT EXISTS idx_threads_integration_bot_id ON threads (integration_bot_id) WHERE integration_bot_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_threads_origin_thread_id ON threads (origin_thread_id) WHERE origin_thread_id IS NOT NULL;

ALTER TABLE external_conversations ADD COLUMN IF NOT EXISTS display_name TEXT NOT NULL DEFAULT '';
ALTER TABLE external_conversations ADD COLUMN IF NOT EXISTS muted BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE external_conversations ADD COLUMN IF NOT EXISTS paused BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE external_conversations ADD COLUMN IF NOT EXISTS read_at TIMESTAMPTZ;
ALTER TABLE external_conversations ADD COLUMN IF NOT EXISTS legacy_thread_id TEXT REFERENCES threads(id) ON DELETE SET NULL;
CREATE INDEX IF NOT EXISTS idx_external_conversations_thread_id ON external_conversations (thread_id) WHERE thread_id IS NOT NULL;

ALTER TABLE issues ADD COLUMN IF NOT EXISTS origin_conversation_id TEXT REFERENCES external_conversations(id) ON DELETE SET NULL;
CREATE INDEX IF NOT EXISTS idx_issues_origin_conversation_id ON issues (origin_conversation_id) WHERE origin_conversation_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS external_conversation_messages (
    id              TEXT PRIMARY KEY,
    conversation_id TEXT NOT NULL REFERENCES external_conversations(id) ON DELETE CASCADE,
    direction       TEXT NOT NULL CHECK (direction IN ('in', 'out')),
    -- external (a person in the chat) | bot (the captain) | owner (sent from galaxia) | connector (a notice)
    sender_kind     TEXT NOT NULL DEFAULT 'external',
    sender_id       TEXT NOT NULL DEFAULT '',
    sender_name     TEXT NOT NULL DEFAULT '',
    text            TEXT NOT NULL DEFAULT '',
    external_id     TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_external_conversation_messages_conv_created
    ON external_conversation_messages (conversation_id, created_at, id);

-- Lark conversations that ran in the captain's main thread: remember that thread as where the
-- earlier history lives, and detach them. The server gives each one its own integration thread
-- when it starts (connectors.Manager.Start), so they keep working.
UPDATE external_conversations e
SET legacy_thread_id = e.thread_id, thread_id = NULL
FROM connectors c
WHERE c.id = e.connector_id AND c.kind = 'lark' AND e.thread_id IS NOT NULL AND e.thread_id = c.bot_id;

-- Group conversations were keyed per @-mention thread root (lark:<chat>:<root>). Now a group chat
-- is one conversation (lark:<chat>) and a topic is one conversation (lark:<chat>:topic:<thread>).
-- Keep the newest old row per new key under the new key; drop the older ones (they only held the
-- reply target of an earlier mention; the history itself is in the captain's main thread).
WITH old AS (
    SELECT e.id, e.connector_id,
        CASE WHEN COALESCE(e.meta->>'threadId', '') <> ''
            THEN 'lark:' || (e.meta->>'chatId') || ':topic:' || (e.meta->>'threadId')
            ELSE 'lark:' || (e.meta->>'chatId')
        END AS new_key,
        ROW_NUMBER() OVER (
            PARTITION BY e.connector_id,
                CASE WHEN COALESCE(e.meta->>'threadId', '') <> ''
                    THEN 'lark:' || (e.meta->>'chatId') || ':topic:' || (e.meta->>'threadId')
                    ELSE 'lark:' || (e.meta->>'chatId')
                END
            ORDER BY e.updated_at DESC, e.id
        ) AS rn
    FROM external_conversations e
    JOIN connectors c ON c.id = e.connector_id AND c.kind = 'lark'
    WHERE COALESCE(e.meta->>'chatType', '') NOT IN ('', 'p2p')
      AND COALESCE(e.meta->>'chatId', '') <> ''
      AND e.external_key LIKE 'lark:%:%'
      AND e.external_key NOT LIKE 'lark:%:topic:%'
)
DELETE FROM external_conversations e
USING old
WHERE e.id = old.id AND old.rn > 1;

UPDATE external_conversations e
SET external_key = CASE WHEN COALESCE(e.meta->>'threadId', '') <> ''
        THEN 'lark:' || (e.meta->>'chatId') || ':topic:' || (e.meta->>'threadId')
        ELSE 'lark:' || (e.meta->>'chatId')
    END
FROM connectors c
WHERE c.id = e.connector_id AND c.kind = 'lark'
  AND COALESCE(e.meta->>'chatType', '') NOT IN ('', 'p2p')
  AND COALESCE(e.meta->>'chatId', '') <> ''
  AND e.external_key LIKE 'lark:%:%'
  AND e.external_key NOT LIKE 'lark:%:topic:%'
  AND NOT EXISTS (
      SELECT 1 FROM external_conversations o
      WHERE o.connector_id = e.connector_id AND o.id <> e.id
        AND o.external_key = CASE WHEN COALESCE(e.meta->>'threadId', '') <> ''
            THEN 'lark:' || (e.meta->>'chatId') || ':topic:' || (e.meta->>'threadId')
            ELSE 'lark:' || (e.meta->>'chatId')
        END
  );

-- Seed the message log with each conversation's last inbound message, so the Integrations view
-- shows something for conversations that predate the log.
INSERT INTO external_conversation_messages (id, conversation_id, direction, sender_kind, sender_id, sender_name, text, external_id, created_at)
SELECT 'seed-' || e.id, e.id, 'in', 'external',
    COALESCE(e.meta->>'senderOpenId', ''), COALESCE(e.meta->>'sender', ''),
    e.meta->>'lastMessageText', COALESCE(e.meta->>'lastMessageId', ''),
    COALESCE(NULLIF(e.meta->>'lastMessageAt', '')::timestamptz, e.updated_at)
FROM external_conversations e
WHERE COALESCE(e.meta->>'lastMessageText', '') <> ''
ON CONFLICT (id) DO NOTHING;
