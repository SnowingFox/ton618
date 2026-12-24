-- 119_node_keep_awake.sql (TON-473): the owner's switch to keep a Mac awake while agents work on it.
ALTER TABLE nodes ADD COLUMN IF NOT EXISTS keep_awake BOOLEAN NOT NULL DEFAULT FALSE;
