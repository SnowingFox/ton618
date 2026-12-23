-- 107_answer_ads.sql (TON-409): a person's switch for ads under answers, on by default. A column of
-- its own and not an id in dismissed_cards: a tab with an old list writes that list back as a whole,
-- and older binaries drop ids they don't know. Either would turn ads on again.
ALTER TABLE user_preferences ADD COLUMN IF NOT EXISTS answer_ads BOOLEAN NOT NULL DEFAULT TRUE;
