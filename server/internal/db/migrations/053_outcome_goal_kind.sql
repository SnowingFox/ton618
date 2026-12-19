-- 053_outcome_goal_kind.sql (TON-179): what kind of goal an outcome is.
--
-- one_time: reach the target once ("cut flaky failures in half"). When the newest reading meets
--           the target, a completion card is posted and the captain writes the acceptance report.
-- ongoing:  reach the target and keep it there ("keep the flaky rate below 2%"); at the target it
--           stays in met_monitoring and the captain acts when the value drifts.
--
-- Existing outcomes were all treated as ongoing, so they are backfilled to 'ongoing' (the column
-- is added with that default); new outcomes default to 'one_time'. Validated in Go.
ALTER TABLE outcomes ADD COLUMN IF NOT EXISTS goal_kind TEXT NOT NULL DEFAULT 'ongoing';
ALTER TABLE outcomes ALTER COLUMN goal_kind SET DEFAULT 'one_time';

-- The scheduled check's prompt (TON-169 wording asked only to measure and say if met). Rewrite
-- untouched ones to the neutral TON-179 prompt; the server keeps it in sync from here on.
UPDATE automations a
SET instructions = 'Outcome check for ' || o.code || ' (' || o.metric || '): record the reading with `galaxia outcomes measure '
        || o.code || ' <value> --note ''<how>''`, then decide what, if anything, to do next.',
    updated_at = NOW()
FROM outcomes o
WHERE a.outcome_id = o.id
  AND a.instructions LIKE 'Outcome check for %: measure it and record the value with %';
