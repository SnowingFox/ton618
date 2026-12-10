-- 005_title_source_and_checkpoints.sql:
-- 1) Track how thread titles were set ('default' | 'auto' | 'user') so auto-naming never overwrites manual titles.
-- 2) Persist per-turn harness message UUIDs / turn IDs and thread resume checkpoint for rewind + file restore.

ALTER TABLE threads ADD COLUMN IF NOT EXISTS title_source TEXT NOT NULL DEFAULT 'default';
ALTER TABLE threads ADD COLUMN IF NOT EXISTS resume_session_at TEXT NOT NULL DEFAULT '';

-- Existing custom titles that aren't the default placeholder are treated as user/preserved titles.
UPDATE threads
SET title_source = 'user'
WHERE title_source = 'default'
  AND title NOT IN ('', 'New Thread', 'New Captain');

ALTER TABLE turns ADD COLUMN IF NOT EXISTS harness_user_message_id TEXT NOT NULL DEFAULT '';
ALTER TABLE turns ADD COLUMN IF NOT EXISTS harness_assistant_message_id TEXT NOT NULL DEFAULT '';
