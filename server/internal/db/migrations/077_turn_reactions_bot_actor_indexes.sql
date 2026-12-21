-- +migrate no-transaction
-- 077_turn_reactions_bot_actor_indexes.sql (TON-317):
-- Create concurrent unique indexes for user and bot actors BEFORE dropping the legacy user-only
-- primary key so draining server binaries retain ON CONFLICT (turn_id, message_key, user_id, emoji)
-- compatibility with zero downtime.

CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS idx_turn_reactions_user_uniq
    ON turn_reactions (turn_id, message_key, user_id, emoji);

CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS idx_turn_reactions_bot_uniq
    ON turn_reactions (turn_id, message_key, bot_id, emoji)
    WHERE bot_id IS NOT NULL;

ALTER TABLE turn_reactions
    DROP CONSTRAINT IF EXISTS turn_reactions_pkey;

ALTER TABLE turn_reactions
    ALTER COLUMN user_id DROP NOT NULL;

ALTER TABLE turn_reactions
    DROP CONSTRAINT IF EXISTS turn_reactions_actor_check;

ALTER TABLE turn_reactions
    ADD CONSTRAINT turn_reactions_actor_check CHECK (
        (actor_kind = 'user' AND user_id IS NOT NULL AND BTRIM(user_id) <> '' AND bot_id IS NULL)
        OR (actor_kind = 'bot' AND bot_id IS NOT NULL AND BTRIM(bot_id) <> '' AND user_id IS NULL)
    ) NOT VALID;

ALTER TABLE turn_reactions
    VALIDATE CONSTRAINT turn_reactions_actor_check;
