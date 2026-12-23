-- 105_ad_claims.sql (TON-393): one row per answer an ad was asked for, so an answer asks at most once
-- and the daily limits per person and for the whole site hold. No topic and no text. Rows go after
-- two days. New table only; older binaries never read it.
CREATE TABLE IF NOT EXISTS ad_claims (
    turn_id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL,
    day     DATE NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_ad_claims_day_user ON ad_claims (day, user_id);
