-- 135_events_shortened_through.sql (TON-562): the newest event of a thread that was taken out of its log, 0 for none. A page
-- that has seen less than that can't catch up from the log and loads the chat again. Nothing takes events out yet.
ALTER TABLE threads ADD COLUMN IF NOT EXISTS events_shortened_through BIGINT NOT NULL DEFAULT 0;
