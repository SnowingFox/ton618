-- 069_turn_reactions_per_message.sql (TON-242):
-- Key reactions per message bubble (turn_id + message_key + user_id + emoji) so human prompt
-- bubbles and assistant answer bubbles never collide, and users can toggle multiple emojis per
-- message. Existing rows safely migrate to message_key = 'assistant'.

ALTER TABLE turn_reactions
    ADD COLUMN IF NOT EXISTS message_key TEXT NOT NULL DEFAULT 'assistant';

DELETE FROM turn_reactions WHERE BTRIM(emoji) = '';

ALTER TABLE turn_reactions
    DROP CONSTRAINT IF EXISTS turn_reactions_message_key_check;

ALTER TABLE turn_reactions
    ADD CONSTRAINT turn_reactions_message_key_check CHECK (BTRIM(message_key) <> '');

ALTER TABLE turn_reactions
    DROP CONSTRAINT IF EXISTS turn_reactions_pkey;

ALTER TABLE turn_reactions
    ADD PRIMARY KEY (turn_id, message_key, user_id, emoji);

DROP INDEX IF EXISTS idx_turn_reactions_thread;

CREATE INDEX IF NOT EXISTS idx_turn_reactions_thread
    ON turn_reactions (thread_id, turn_id, message_key);
