-- 129_turn_caused_via.sql (TON-528): how the person in caused_by was signed in when they caused a turn.
--
-- web | desktop | cli | api_key | chat, '' = not known, which is everything from before this column and all that an older server
-- writes. caused_directly: it is that person's own message or decision, and not what followed from another turn. Both only
-- get weaker while a turn runs. Metadata only (constant defaults), and no older binary reads them.

ALTER TABLE turns ADD COLUMN IF NOT EXISTS caused_via TEXT NOT NULL DEFAULT '';
ALTER TABLE turns ADD COLUMN IF NOT EXISTS caused_directly BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE thread_queued_messages ADD COLUMN IF NOT EXISTS caused_via TEXT NOT NULL DEFAULT '';
ALTER TABLE thread_queued_messages ADD COLUMN IF NOT EXISTS caused_directly BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE thread_notes ADD COLUMN IF NOT EXISTS caused_via TEXT NOT NULL DEFAULT '';
ALTER TABLE thread_notes ADD COLUMN IF NOT EXISTS caused_directly BOOLEAN NOT NULL DEFAULT FALSE;
-- What a timer or an automation starts is never the person's own message.
ALTER TABLE thread_wakeups ADD COLUMN IF NOT EXISTS caused_via TEXT NOT NULL DEFAULT '';
ALTER TABLE automations ADD COLUMN IF NOT EXISTS caused_via TEXT NOT NULL DEFAULT '';
