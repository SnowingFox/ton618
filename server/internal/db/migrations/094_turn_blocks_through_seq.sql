-- 094_turn_blocks_through_seq.sql (TON-357): the last event a turn's stored blocks contain.
--   a number = the blocks are the turn's exact state at that event; a read applies later events.
--   NULL     = the turn ended and its blocks are complete, or an older server runs it (a read then
--              rebuilds a running turn from its events).
-- Metadata-only (nullable, no default): no table rewrite, and older binaries never read it.
ALTER TABLE turns ADD COLUMN IF NOT EXISTS blocks_through_seq BIGINT;
