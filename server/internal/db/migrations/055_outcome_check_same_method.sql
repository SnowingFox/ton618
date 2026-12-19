-- 055_outcome_check_same_method.sql (TON-192): data only, no schema change.
--
-- An outcome's readings only compare when they are measured the same way (window, statistic,
-- population). The scheduled check's prompt now asks for that and for the window and sample size
-- in the note. Rewrite the untouched TON-179 prompts (migration 053's wording) to the new one; an
-- edited prompt stays. The server keeps it in sync from here on (OutcomeCheckPrompt).
UPDATE automations a
SET instructions = 'Outcome check for ' || o.code || ' (' || o.metric || '): measure it the same way as the previous readings '
        || '(same window and statistic) and note the window and sample size: `galaxia outcomes measure ' || o.code
        || ' <value> --note ''<how; window; sample size>''`. Then decide what, if anything, to do next.',
    updated_at = NOW()
FROM outcomes o
WHERE a.outcome_id = o.id
  AND a.instructions = 'Outcome check for ' || o.code || ' (' || o.metric || '): record the reading with `galaxia outcomes measure '
        || o.code || ' <value> --note ''<how>''`, then decide what, if anything, to do next.';
