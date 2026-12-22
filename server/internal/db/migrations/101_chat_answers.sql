-- 101_chat_answers.sql (TON-395): what a turn has to say in a chat (a Lark group), until it is there.
--
-- A turn that ends stores its answer here before it counts as ended, and a server that is connected to the
-- chat takes it and sends it. So a hot reload or a crash never loses an answer, and two servers never both
-- send one. A reply the agent sends itself (`ton connectors reply`) has a row too: with one, the text the
-- turn ended with is not sent on top. New table only; older binaries never read it.
CREATE TABLE IF NOT EXISTS chat_answers (
    id              TEXT PRIMARY KEY,
    turn_id         TEXT NOT NULL REFERENCES turns(id) ON DELETE CASCADE,
    conversation_id TEXT NOT NULL,
    explicit        BOOLEAN NOT NULL,           -- the agent sent it itself
    content         JSONB NOT NULL,
    parts           TEXT[] NOT NULL DEFAULT '{}', -- the parts that are in the chat
    tries           INTEGER NOT NULL DEFAULT 0, -- also names who has it: every claim counts one up
    try_at          TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(), -- not before; while it is being sent: its claim ends
    settled_at      TIMESTAMPTZ,                -- all of it is in the chat, or it never will be (error)
    error           TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX IF NOT EXISTS idx_chat_answers_conversation ON chat_answers (conversation_id, turn_id);
CREATE INDEX IF NOT EXISTS idx_chat_answers_due ON chat_answers (try_at) WHERE settled_at IS NULL AND NOT explicit;
