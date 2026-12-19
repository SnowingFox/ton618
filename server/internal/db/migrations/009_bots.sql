-- 009_bots.sql: Bots (upgraded Captains) keep notes in a home folder on their execution target.
-- Absolute path on the target, e.g. /home/dev/.galaxia/bots/ops-1a2b3c4d; empty until first created.
ALTER TABLE threads ADD COLUMN IF NOT EXISTS bot_home TEXT NOT NULL DEFAULT '';
