-- 058_dismissed_cards.sql (TON-196): sidebar cards a person closed ("Finish setting up", the
-- Magpie card). A JSON array of card ids, per person, so a dismissal follows them across
-- browsers and the desktop app. Unknown ids are ignored by the server.
ALTER TABLE user_preferences ADD COLUMN IF NOT EXISTS dismissed_cards JSONB NOT NULL DEFAULT '[]'::jsonb;
