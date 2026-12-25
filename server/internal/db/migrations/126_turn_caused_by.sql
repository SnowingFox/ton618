-- 126_turn_caused_by.sql (TON-499): the person who is confirmed to have caused a turn.
--
-- '' = not known: the clock, a budget, GitHub, and everything from before this column. It is written once, when the
-- message comes in, and never worked out from who the turn acts for. A message that waits (in the queue, for the
-- owner's next turn, for its time) keeps it until its turn starts. No foreign key: it stays when the account is deleted.

ALTER TABLE turns ADD COLUMN IF NOT EXISTS caused_by TEXT NOT NULL DEFAULT '';
ALTER TABLE thread_queued_messages ADD COLUMN IF NOT EXISTS caused_by TEXT NOT NULL DEFAULT '';
ALTER TABLE thread_notes ADD COLUMN IF NOT EXISTS caused_by TEXT NOT NULL DEFAULT '';
ALTER TABLE thread_wakeups ADD COLUMN IF NOT EXISTS caused_by TEXT NOT NULL DEFAULT '';

-- Another person set it off, confirmed or not: only a message that the thread's owner writes takes it along.
ALTER TABLE thread_notes ADD COLUMN IF NOT EXISTS for_owner BOOLEAN NOT NULL DEFAULT FALSE;
-- What waits for that reason since #468 (few rows, idx_thread_notes_waiting).
UPDATE thread_notes SET for_owner = TRUE WHERE read_at IS NULL AND message LIKE '%[ton618: another person set this off, not your owner.%';
