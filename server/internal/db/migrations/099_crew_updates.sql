-- 099_crew_updates.sql (TON-386): how a crew turn ended, until its captain has heard it.
--
-- One row per crew turn, written before the turn counts as ended. A server that stops before the captain
-- has it (as a turn, a message to a running turn, or a queued message) leaves it here, and the next one
-- delivers it. The order is the order of the turns, never the time of saving: a result that is saved late
-- is still older than the results of later turns.

CREATE TABLE IF NOT EXISTS crew_updates (
    turn_id    TEXT PRIMARY KEY REFERENCES turns(id) ON DELETE CASCADE,
    turn_index INTEGER NOT NULL,
    bot_id     TEXT NOT NULL,               -- the thread it is for
    thread_id  TEXT NOT NULL,               -- the crew thread it is about
    status     TEXT NOT NULL,
    summary    TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    taken_at   TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(), -- when a server last took it on
    settled_at TIMESTAMPTZ                  -- the captain has it or a newer one, or will never get it
);
