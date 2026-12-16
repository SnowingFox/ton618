-- 052_turn_intent.sql (TON-176): what a person's message was sent as, when it was a command.
--
-- "outcome_new" marks the turn a person started with the New outcome dialog or
-- `/outcomes new <goal>`. The harness still receives the plain "New outcome: <goal>" text;
-- the marker lets the transcript show it as a command and the outcome link back to it.
-- Empty = an ordinary message. Unlike `source`, an intent never means "not the owner".
ALTER TABLE turns ADD COLUMN IF NOT EXISTS intent TEXT NOT NULL DEFAULT '';

-- The kickoff an outcome came from: the person's "new outcome" message (a turn, or a steer
-- inside a running turn) on the captain thread. Set when the captain proposes the outcome; the
-- outcome's Activity shows "Started from chat" linking back to it.
ALTER TABLE outcomes ADD COLUMN IF NOT EXISTS kickoff_thread_id TEXT NOT NULL DEFAULT '';
ALTER TABLE outcomes ADD COLUMN IF NOT EXISTS kickoff_turn_id TEXT NOT NULL DEFAULT '';
ALTER TABLE outcomes ADD COLUMN IF NOT EXISTS kickoff_steer_id TEXT NOT NULL DEFAULT '';
