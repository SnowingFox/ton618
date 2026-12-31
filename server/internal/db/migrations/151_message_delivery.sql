-- 151_message_delivery.sql (TON-635): whether the agent has a turn's message. 'pending' until the agent confirms it, then
-- 'delivered'. When the turn ended before that, the thread's next turn takes the message along, unless it went back to the
-- composer of whoever wrote it: 'withdrawn'. '' = not known, a turn of an older server. Only new columns with a constant
-- default: no table is rewritten, and the previous binary ignores them.
ALTER TABLE turns ADD COLUMN IF NOT EXISTS delivery TEXT NOT NULL DEFAULT '';
-- The agent's own session that holds the turn. A long session goes on in a new file after a compaction, and a rewind to an
-- older turn needs the file from before.
ALTER TABLE turns ADD COLUMN IF NOT EXISTS harness_session_id TEXT NOT NULL DEFAULT '';
-- The turn that a note was sent into, '' for one that waits for whichever comes next. When that turn is run again in its
-- place, the note stays where it was sent.
ALTER TABLE thread_notes ADD COLUMN IF NOT EXISTS sent_to TEXT NOT NULL DEFAULT '';
