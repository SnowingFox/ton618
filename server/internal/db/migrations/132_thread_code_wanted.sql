-- 132_thread_code_wanted.sql (TON-545): somebody asked for the code of a cloud thread that was started without it. The mode
-- stays 'empty' until the code is there, so a server from before, which doesn't read this column, goes on without the code.
-- After that it is true until a turn has told the agent.
ALTER TABLE cloud_thread_sync ADD COLUMN IF NOT EXISTS code_wanted BOOLEAN NOT NULL DEFAULT FALSE;
