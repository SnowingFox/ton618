-- 104_cut_turns.sql (TON-374): what is known about the agent of a turn that a server stop or crash cut.
--
-- turns.agent_stopped: TRUE = the turn's agent has reported its end. FALSE = that is not known, so it may
-- still work. NULL = the turn was not cut, or an older server ended it.
-- threads.warn_after_cut: the next agent that can read it is told that the last run was cut.
-- thread_queued_messages.after_cut: the message waited behind the cut turn with this id. It starts only when
-- a person sends it.
-- Metadata only; older binaries read none of them.
ALTER TABLE turns
    ADD COLUMN IF NOT EXISTS agent_stopped BOOLEAN;
ALTER TABLE threads
    ADD COLUMN IF NOT EXISTS warn_after_cut BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE thread_queued_messages
    ADD COLUMN IF NOT EXISTS after_cut TEXT NOT NULL DEFAULT '';
