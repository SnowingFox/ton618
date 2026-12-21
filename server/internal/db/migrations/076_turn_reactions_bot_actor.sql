-- 076_turn_reactions_bot_actor.sql (TON-317):
-- Expand turn_reactions to support bot/captain actors without violating turn_reactions.user_id FK.
-- Transactional metadata-only step (constant default + nullable FK); concurrent unique indexes and
-- constraint swap run non-transactionally in 077_turn_reactions_bot_actor_indexes.sql.

ALTER TABLE turn_reactions
    ADD COLUMN IF NOT EXISTS actor_kind TEXT NOT NULL DEFAULT 'user';

ALTER TABLE turn_reactions
    ADD COLUMN IF NOT EXISTS bot_id TEXT REFERENCES threads(id) ON DELETE CASCADE;
