-- 055_outcome_definitions.sql (TON-192): how an outcome's metric is measured (its 口径), and
-- what each reading was measured over.
--
-- outcomes.definition holds the current measurement definition (JSON validated in Go):
--   statistic   p50 | p90 | p95 | p99 | mean | count | sum | rate | value
--   window      {kind: rolling, days: N} | {kind: calendar, period: day|week|month|quarter} | {kind: point}
--   population  plain text ("merged MRs that ran Frontend typecheck, main")
--   source      where the numbers come from (CI system, query, script path)
--   command     optional reproducible command
--   minSample   minimum sample size (0 = none)
--   derived     true when ton618 guessed it from the title (rows that predate definitions)
-- It is set when the captain proposes and approved with Track goal. Changing it afterwards is a
-- decision (outcome_requests kind 'definition'); approval bumps definition_version and adds a row
-- to outcome_definitions, which keeps every version (the chart's "Definition changed" markers).
--
-- Each reading records its window, sample size and the definition version it was measured
-- under. conformance is ok (checked against that definition), off (failed the check; off_reason
-- says why: kept in Activity, off the chart, never moves the status) or unknown (recorded before
-- this migration: kept on the chart, marked "window not recorded").
--
-- Existing outcomes get version 1 with a definition derived from title/metric/unit.

ALTER TABLE outcomes ADD COLUMN IF NOT EXISTS definition JSONB;
ALTER TABLE outcomes ADD COLUMN IF NOT EXISTS definition_version INTEGER NOT NULL DEFAULT 1;

CREATE TABLE IF NOT EXISTS outcome_definitions (
    outcome_id       TEXT NOT NULL REFERENCES outcomes(id) ON DELETE CASCADE,
    version          INTEGER NOT NULL,
    definition       JSONB NOT NULL,
    -- The baseline measured under this version (NULL until the captain re-measures after a change).
    baseline         DOUBLE PRECISION,
    effective_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    approved_by_name TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (outcome_id, version)
);

ALTER TABLE outcome_measurements ADD COLUMN IF NOT EXISTS window_start TIMESTAMPTZ;
ALTER TABLE outcome_measurements ADD COLUMN IF NOT EXISTS window_end TIMESTAMPTZ;
ALTER TABLE outcome_measurements ADD COLUMN IF NOT EXISTS sample_size INTEGER;
ALTER TABLE outcome_measurements ADD COLUMN IF NOT EXISTS definition_version INTEGER NOT NULL DEFAULT 1;
ALTER TABLE outcome_measurements ADD COLUMN IF NOT EXISTS conformance TEXT NOT NULL DEFAULT 'unknown';
ALTER TABLE outcome_measurements ADD COLUMN IF NOT EXISTS off_reason TEXT NOT NULL DEFAULT '';

-- Derive a version-1 definition for outcomes that have none: the statistic and window named in
-- the title or metric ("… p90 (14 天滚动)" → p90 over a rolling 14-day window).
WITH src AS (
    SELECT id, lower(title || ' ' || metric) AS t, lower(trim(unit)) AS u
    FROM outcomes WHERE definition IS NULL
), parsed AS (
    SELECT id,
        CASE
            WHEN t ~ 'p(50|90|95|99)' THEN 'p' || substring(t from 'p(50|90|95|99)')
            WHEN t ~ '(median|中位)' THEN 'p50'
            WHEN t ~ '(mean|average|avg|平均)' THEN 'mean'
            WHEN u IN ('%', 'pct', 'percent') OR t ~ '(rate|ratio|percent|%|率)' THEN 'rate'
            WHEN t ~ '(count|number of|数量|个数|次数)' THEN 'count'
            ELSE 'value'
        END AS statistic,
        substring(t from '(\d+)\s*-?\s*(?:天|日|days?|d)(?![a-z])') AS days,
        CASE
            WHEN t ~ '(weekly|per week|每周|周度)' THEN 'week'
            WHEN t ~ '(monthly|per month|每月|月度)' THEN 'month'
            WHEN t ~ '(daily|per day|每天|每日)' THEN 'day'
            ELSE ''
        END AS period
    FROM src
)
UPDATE outcomes o
SET definition = jsonb_build_object(
        'statistic', p.statistic,
        'window', CASE
            WHEN p.days IS NOT NULL AND length(p.days) <= 4 AND p.days::int BETWEEN 1 AND 3650 THEN jsonb_build_object('kind', 'rolling', 'days', p.days::int)
            WHEN p.period <> '' THEN jsonb_build_object('kind', 'calendar', 'period', p.period)
            ELSE jsonb_build_object('kind', 'point')
        END,
        'derived', true)
FROM parsed p
WHERE o.id = p.id;

INSERT INTO outcome_definitions (outcome_id, version, definition, baseline, effective_at, approved_by_name)
SELECT id, definition_version, definition, baseline, COALESCE(approved_at, created_at), approved_by_name
FROM outcomes WHERE definition IS NOT NULL
ON CONFLICT (outcome_id, version) DO NOTHING;

-- The scheduled check's prompt: rewrite the untouched TON-179 prompts to the TON-192 one (measure
-- exactly as the definition says, with the window and sample size). The server keeps it in sync.
UPDATE automations a
SET instructions = 'Outcome check for ' || o.code || ' (' || o.metric || '): measure exactly as the outcome''s definition says '
        || '(window, statistic, population; `ton outcomes show ' || o.code || '`) and record it with its window and sample size: '
        || '`ton outcomes measure ' || o.code || ' <value> --window-start <t> --window-end <t> --n <n> --note ''<how>''`. '
        || 'If you can''t measure it that way, say so instead of recording a number. Then decide what, if anything, to do next.',
    updated_at = NOW()
FROM outcomes o
WHERE a.outcome_id = o.id
  AND a.instructions = 'Outcome check for ' || o.code || ' (' || o.metric || '): record the reading with `ton outcomes measure '
        || o.code || ' <value> --note ''<how>''`, then decide what, if anything, to do next.';
