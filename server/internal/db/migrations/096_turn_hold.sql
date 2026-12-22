-- 096_turn_hold.sql (TON-386): an operator holds new turns while an update is installed.
--
-- turn_hold has one row. While held_until is in the future and ended_at is not set, no turn is
-- created on any server that shares this database. Messages, crew wake-ups, automations and timers
-- wait in thread_queued_messages and run after it.
-- thread_queued_messages.held marks what waits for the hold; options are the settings it was sent
-- with. start_error: it could not start afterwards. It is kept for its sender and no longer blocks.

CREATE TABLE IF NOT EXISTS turn_hold (
    id           BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (id),
    started_at   TIMESTAMPTZ,
    started_by   TEXT NOT NULL DEFAULT '',
    held_until   TIMESTAMPTZ,
    ended_at     TIMESTAMPTZ,
    ended_reason TEXT NOT NULL DEFAULT ''   -- 'resumed' | 'expired'
);
INSERT INTO turn_hold (id) VALUES (TRUE) ON CONFLICT (id) DO NOTHING;

ALTER TABLE thread_queued_messages
    ADD COLUMN IF NOT EXISTS held        BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS options     JSONB,
    ADD COLUMN IF NOT EXISTS start_error TEXT NOT NULL DEFAULT '';
