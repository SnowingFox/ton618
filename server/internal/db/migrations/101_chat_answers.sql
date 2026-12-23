-- 101_chat_answers.sql (TON-395): what is said in a chat (a Lark group) or on GitHub, until it is there.
--
-- One row per delivery: a reply the agent sends itself (`ton connectors reply`), or what a turn ended with.
-- Its messages are stored before the first one goes out and never change, and the chat app's key for each is
-- made of the row's id and the message's number. So any server can go on with it after a crash or a hot
-- reload, and a repeated message is recognized. New table only; older binaries never read it.
CREATE TABLE IF NOT EXISTS chat_answers (
    id              TEXT PRIMARY KEY,
    turn_id         TEXT NOT NULL REFERENCES turns(id) ON DELETE CASCADE,
    conversation_id TEXT NOT NULL REFERENCES external_conversations(id) ON DELETE CASCADE,
    own             BOOLEAN NOT NULL,           -- the agent's own reply; else what the turn ended with
    content         JSONB NOT NULL,
    messages        TEXT[],                     -- as the chat app is asked to post them, in order
    sent            INTEGER NOT NULL DEFAULT 0, -- how many of them are in the chat
    claim           INTEGER NOT NULL DEFAULT 0, -- counts who had it, so an old one notices that it lost it
    tries           INTEGER NOT NULL DEFAULT 0, -- how often a server took it to send it
    try_at          TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(), -- the claim ends, or the next try
    error           TEXT NOT NULL DEFAULT '',   -- why it is not complete
    settled_at      TIMESTAMPTZ,                -- it is in the chat, or the thread says that it is not
    created_at      TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX IF NOT EXISTS idx_chat_answers_turn ON chat_answers (turn_id);
CREATE INDEX IF NOT EXISTS idx_chat_answers_conversation ON chat_answers (conversation_id);
CREATE INDEX IF NOT EXISTS idx_chat_answers_due ON chat_answers (try_at) WHERE settled_at IS NULL;
