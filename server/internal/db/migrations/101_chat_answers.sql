-- 101_chat_answers.sql (TON-395): what is said in a chat (a Lark group) in answer to a message there.
--
-- One row per incoming message. Whoever answers it claims the row first: the captain with a reply of its own
-- (`ton connectors reply`), or a server that sends what the turn ended with. So a hot reload or a crash never
-- loses an answer, and two never answer at once. New table only; older binaries never read it.
CREATE TABLE IF NOT EXISTS chat_answers (
    id              TEXT PRIMARY KEY,
    conversation_id TEXT NOT NULL REFERENCES external_conversations(id) ON DELETE CASCADE,
    messages        TEXT[] NOT NULL,            -- what is answered: a turn can take several messages
    ending          JSONB,                      -- what the turn ended with (NULL while it runs)
    settled_at      TIMESTAMPTZ,                -- the ending is dealt with
    replies         INTEGER NOT NULL DEFAULT 0, -- how many replies of its own the captain began
    reply_error     TEXT NOT NULL DEFAULT '',   -- why the last of them is not complete
    parts           TEXT[] NOT NULL DEFAULT '{}', -- one entry per message that is in the chat
    holder          TEXT NOT NULL DEFAULT '',   -- who sends now: ending, ending-sending or the reply's content key
    claim           INTEGER NOT NULL DEFAULT 0, -- counts the holders, so an old one notices that it lost the row
    tries           INTEGER NOT NULL DEFAULT 0, -- of sending the ending
    try_at          TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(), -- the claim ends, or the next try of the ending
    error           TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX IF NOT EXISTS idx_chat_answers_conversation ON chat_answers (conversation_id);
CREATE INDEX IF NOT EXISTS idx_chat_answers_due ON chat_answers (try_at) WHERE ending IS NOT NULL AND settled_at IS NULL;
