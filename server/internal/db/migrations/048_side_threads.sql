-- 048_side_threads.sql (TON-163): a side thread is a real thread opened beside another one.
--
-- It runs on its parent's machine and working directory, starts with the parent's conversation,
-- is read-only (explores and answers, never changes code), and takes its sharing from the parent.
-- Side threads appear only in their parent's side panel, never in thread lists. Deleting the
-- parent deletes its side threads.
ALTER TABLE threads ADD COLUMN IF NOT EXISTS parent_thread_id TEXT REFERENCES threads(id) ON DELETE CASCADE;
CREATE INDEX IF NOT EXISTS threads_parent_thread_id_idx ON threads (parent_thread_id) WHERE parent_thread_id IS NOT NULL;
