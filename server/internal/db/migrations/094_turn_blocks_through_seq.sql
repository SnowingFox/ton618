-- 094_turn_blocks_through_seq.sql (TON-357): the last event a turn's stored blocks contain.
--   a number = the blocks are the turn's exact state at that event; a read applies later events.
--   -1       = the turn ended and its blocks are complete.
--   NULL     = an older server ran the turn. A read rebuilds a running one from its events, and
--              completes one that a server restart cut short once. Any other is taken as complete.
-- Metadata-only (nullable, no default): no table rewrite, and older binaries never read it.
ALTER TABLE turns ADD COLUMN IF NOT EXISTS blocks_through_seq BIGINT;
