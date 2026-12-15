-- 041_thread_editors.sql (TON-116): thread sharing. A thread's general access stays in
-- threads.visibility ('workspace' = every member can view, 'private' = only the creator and the
-- editors can see it). editor_user_ids lists the workspace members the creator gave edit access:
-- only the creator and these users may send, steer, decide or change the thread; everyone else
-- who can see it is read-only. Existing threads start with no editors.
ALTER TABLE threads ADD COLUMN IF NOT EXISTS editor_user_ids TEXT[] NOT NULL DEFAULT '{}';
CREATE INDEX IF NOT EXISTS idx_threads_editor_user_ids ON threads USING GIN (editor_user_ids);
