-- 063_outcomes_unified_approval.sql (TON-226):
-- 1. Unified outcome approval card: store the agreed measuring method (proof), execution machine
--    (cloud or local + size), and models on outcomes; migrate existing pending `track` requests
--    and pending initial `budget` requests (on unapproved outcomes) into single `approve` requests
--    with 3 budget tiers so owners see one card instead of two.
-- 2. Scheduled automation quota/429 retry: persist retry_at and retry_count on automation_runs so
--    runs that fail on quota/rate-limit retry automatically after the provider's reset time across
--    server restarts and hot reloads.
-- Additive and idempotent.

ALTER TABLE outcomes ADD COLUMN IF NOT EXISTS proof TEXT NOT NULL DEFAULT '';
ALTER TABLE outcomes ADD COLUMN IF NOT EXISTS machine TEXT NOT NULL DEFAULT '';
ALTER TABLE outcomes ADD COLUMN IF NOT EXISTS machine_label TEXT NOT NULL DEFAULT '';
ALTER TABLE outcomes ADD COLUMN IF NOT EXISTS models TEXT NOT NULL DEFAULT '';

ALTER TABLE automation_runs ADD COLUMN IF NOT EXISTS retry_at TIMESTAMPTZ;
ALTER TABLE automation_runs ADD COLUMN IF NOT EXISTS retry_count INTEGER NOT NULL DEFAULT 0;

CREATE INDEX IF NOT EXISTS idx_automation_runs_retry ON automation_runs (retry_at)
    WHERE retry_at IS NOT NULL;

-- Migrate pending `track` requests (old two-card proposal step) and pending initial `budget`
-- requests on unapproved outcomes into unified `approve` requests with 3 budget tiers.
-- Top-up budget requests on already-approved outcomes (budget_approved_at IS NOT NULL) stay `budget`.
WITH candidates AS (
    SELECT DISTINCT ON (r.outcome_id)
        r.id,
        o.metric,
        o.unit,
        o.direction,
        o.goal_kind,
        o.baseline,
        o.target,
        o.cadence,
        o.goal,
        CASE
            WHEN (r.payload->>'oneTimeUsd') ~ '^[0-9]+(\.[0-9]+)?$'
                 AND (r.payload->>'oneTimeUsd')::double precision > 0
            THEN LEAST(1000000::double precision, (r.payload->>'oneTimeUsd')::double precision)
            WHEN (r.payload->>'recurringUsd') ~ '^[0-9]+(\.[0-9]+)?$'
                 AND (r.payload->>'recurringUsd')::double precision > 0
            THEN 0::double precision
            ELSE 45::double precision
        END AS base_usd,
        CASE
            WHEN (r.payload->>'recurringUsd') ~ '^[0-9]+(\.[0-9]+)?$'
                 AND (r.payload->>'recurringUsd')::double precision > 0
            THEN LEAST(1000000::double precision, (r.payload->>'recurringUsd')::double precision)
            ELSE 0::double precision
        END AS rec_usd,
        COALESCE(r.payload->>'recurringPeriod', '') AS rec_period,
        COALESCE(NULLIF(r.payload->>'summary', ''), NULLIF(r.payload->>'reason', ''), o.goal, '') AS summary_text
    FROM outcome_requests r
    JOIN outcomes o ON o.id = r.outcome_id
    WHERE r.state = 'pending'
      AND (
          r.kind = 'track'
          OR (r.kind = 'budget' AND o.budget_approved_at IS NULL AND o.status IN ('scoping', 'awaiting_approval'))
      )
      AND NOT EXISTS (
          SELECT 1 FROM outcome_requests r2
          WHERE r2.outcome_id = r.outcome_id
            AND r2.kind = 'approve'
            AND r2.state = 'pending'
      )
    ORDER BY r.outcome_id, CASE WHEN r.kind = 'budget' THEN 0 ELSE 1 END, r.created_at DESC
),
tiered AS (
    SELECT
        c.*,
        CASE
            WHEN c.base_usd <= 0 THEN 0::double precision
            WHEN c.base_usd = 45 THEN 15::double precision
            WHEN c.base_usd < 10 THEN FLOOR(c.base_usd * 0.5)
            ELSE GREATEST(5::double precision, LEAST(c.base_usd - 1, ROUND((c.base_usd * 0.35) / 5.0) * 5.0))
        END AS pilot_usd,
        CASE
            WHEN c.base_usd <= 0 THEN 0::double precision
            WHEN c.base_usd = 45 THEN 120::double precision
            WHEN c.base_usd < 10 THEN LEAST(1000000::double precision, GREATEST(c.base_usd + 5, ROUND(c.base_usd * 2.5)))
            ELSE LEAST(1000000::double precision, GREATEST(c.base_usd + 5, ROUND((c.base_usd * 2.5) / 5.0) * 5.0))
        END AS full_usd,
        CASE
            WHEN c.base_usd <= 0 AND c.rec_usd > 0 THEN
                CASE
                    WHEN c.rec_usd < 10 THEN FLOOR(c.rec_usd * 0.5)
                    ELSE GREATEST(5::double precision, LEAST(c.rec_usd - 1, ROUND((c.rec_usd * 0.5) / 5.0) * 5.0))
                END
            ELSE c.rec_usd
        END AS pilot_rec_usd,
        CASE
            WHEN c.base_usd <= 0 AND c.rec_usd > 0 THEN LEAST(1000000::double precision, GREATEST(c.rec_usd + 5, ROUND((c.rec_usd * 2.0) / 5.0) * 5.0))
            ELSE c.rec_usd
        END AS full_rec_usd
    FROM candidates c
)
UPDATE outcome_requests r
SET
    kind = 'approve',
    payload = r.payload
        || jsonb_strip_nulls(jsonb_build_object(
            'metric', t.metric,
            'unit', NULLIF(t.unit, ''),
            'direction', t.direction,
            'kind', t.goal_kind,
            'baseline', t.baseline,
            'target', t.target,
            'cadence', NULLIF(t.cadence, ''),
            'summary', NULLIF(t.summary_text, ''),
            'oneTimeUsd', t.base_usd,
            'recurringUsd', CASE WHEN t.rec_usd > 0 THEN t.rec_usd ELSE NULL END,
            'recurringPeriod', CASE WHEN t.rec_usd > 0 AND t.rec_period <> '' THEN t.rec_period ELSE NULL END
        ))
        || CASE
            WHEN jsonb_typeof(r.payload->'tiers') = 'array' AND jsonb_array_length(r.payload->'tiers') > 0
            THEN '{}'::jsonb
            ELSE jsonb_build_object(
                'tiers',
                (CASE
                    WHEN (t.base_usd > 0 AND t.pilot_usd > 0 AND t.pilot_usd < t.base_usd)
                      OR (t.base_usd <= 0 AND t.pilot_rec_usd > 0 AND t.pilot_rec_usd < t.rec_usd)
                    THEN jsonb_build_array(jsonb_strip_nulls(jsonb_build_object(
                        'oneTimeUsd', t.pilot_usd,
                        'recurringUsd', CASE WHEN t.pilot_rec_usd > 0 THEN t.pilot_rec_usd ELSE NULL END,
                        'recurringPeriod', CASE WHEN t.pilot_rec_usd > 0 AND t.rec_period <> '' THEN t.rec_period ELSE NULL END,
                        'label', 'Pilot'
                    )))
                    ELSE '[]'::jsonb
                END)
                || jsonb_build_array(jsonb_strip_nulls(jsonb_build_object(
                    'oneTimeUsd', t.base_usd,
                    'recurringUsd', CASE WHEN t.rec_usd > 0 THEN t.rec_usd ELSE NULL END,
                    'recurringPeriod', CASE WHEN t.rec_usd > 0 AND t.rec_period <> '' THEN t.rec_period ELSE NULL END,
                    'label', 'Suggested',
                    'suggested', true
                )))
                || (CASE
                    WHEN (t.base_usd > 0 AND t.full_usd > t.base_usd)
                      OR (t.base_usd <= 0 AND t.full_rec_usd > t.rec_usd)
                    THEN jsonb_build_array(jsonb_strip_nulls(jsonb_build_object(
                        'oneTimeUsd', t.full_usd,
                        'recurringUsd', CASE WHEN t.full_rec_usd > 0 THEN t.full_rec_usd ELSE NULL END,
                        'recurringPeriod', CASE WHEN t.full_rec_usd > 0 AND t.rec_period <> '' THEN t.rec_period ELSE NULL END,
                        'label', 'Extended'
                    )))
                    ELSE '[]'::jsonb
                END)
            )
        END
FROM tiered t
WHERE r.id = t.id;

-- If an unapproved outcome somehow had both a pending approve request and a competing pending track
-- or initial budget request, supersede the leftover competing request.
UPDATE outcome_requests r
SET state = 'declined', decided_at = NOW(), decided_by_name = 'superseded'
WHERE r.state = 'pending'
  AND (
      r.kind = 'track'
      OR (
          r.kind = 'budget'
          AND EXISTS (
              SELECT 1 FROM outcomes o
              WHERE o.id = r.outcome_id
                AND o.budget_approved_at IS NULL
                AND o.status IN ('proposed', 'scoping', 'awaiting_approval')
          )
      )
  )
  AND EXISTS (
      SELECT 1 FROM outcome_requests r2
      WHERE r2.outcome_id = r.outcome_id
        AND r2.kind = 'approve'
        AND r2.state = 'pending'
  );
