-- 104_cut_turns.sql (TON-374): what is known about the agent of a turn that a server stop or crash cut.
--
-- agent_stopped: TRUE = everything the turn started to run its agent has reported its end. FALSE = that is
-- not known, so it may still work. NULL = the turn was not cut, or an older server ended it.
-- after_cut: the message waited behind the cut turn with this id. It starts only when a person sends it.
-- Metadata only; older binaries read neither.
ALTER TABLE turns
    ADD COLUMN IF NOT EXISTS agent_stopped BOOLEAN;
ALTER TABLE thread_queued_messages
    ADD COLUMN IF NOT EXISTS after_cut TEXT NOT NULL DEFAULT '';
