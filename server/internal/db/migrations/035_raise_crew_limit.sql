-- 035_raise_crew_limit.sql:
-- The default live-crew cap of a captain was 4, and the captain dialog saved that default
-- into bot_config, so every captain was held to 4 crew. The default is now 32 (the new
-- upper bound). Captains whose stored value is still the old default of 4 move to 32;
-- values someone chose on purpose (anything other than 4) are kept.
UPDATE threads
SET bot_config = jsonb_set(bot_config, '{maxConcurrentCrew}', '32'::jsonb)
WHERE is_captain
  AND bot_config IS NOT NULL
  AND bot_config ? 'maxConcurrentCrew'
  AND (bot_config->>'maxConcurrentCrew')::int = 4;
