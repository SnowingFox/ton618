-- 033_integration_avatars.sql: cache resolved user/group avatar URLs on external conversations (TON-82).

ALTER TABLE external_conversations ADD COLUMN IF NOT EXISTS avatar_url TEXT NOT NULL DEFAULT '';
