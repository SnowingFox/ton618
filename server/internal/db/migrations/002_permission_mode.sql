-- 002_permission_mode.sql: Persist per-thread permission mode across sessions
ALTER TABLE threads ADD COLUMN IF NOT EXISTS permission_mode TEXT NOT NULL DEFAULT 'default';
