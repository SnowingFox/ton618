-- 025_claude_usage_deltas.sql:
-- Claude Code turns stored the CLI's running session totals (modelUsage, total_cost_usd) as
-- each turn's usage, so summing turns over-counted a resumed thread many times over. Rewrite
-- claude-code rows to the difference from the thread's previous row when every counter grew
-- (a carried-over running total); rows where any counter dropped started a fresh count and
-- are kept as they are. Differences are computed into a temp table before any row is
-- rewritten, so they always come from the original values, never from rewritten rows.
--
-- Only rows written from a `result` frame form the chain (cost_usd > 0: the CLI prices every
-- result). Rows with cost 0 hold live stream usage of a turn that never got a result; they are
-- already per-turn and are neither rewritten nor used as a previous row. reasoning_tokens came
-- from per-turn thinking counts and are left unchanged.
--
-- Reversible: the original rows are kept in turn_usage_backup_pre_delta. To undo:
--   UPDATE turn_usage u SET input_tokens = b.input_tokens, output_tokens = b.output_tokens,
--     cache_read_tokens = b.cache_read_tokens, cache_write_tokens = b.cache_write_tokens,
--     total_tokens = b.total_tokens, cost_usd = b.cost_usd,
--     context_used_percent = b.context_used_percent
--   FROM turn_usage_backup_pre_delta b WHERE b.id = u.id;
-- then recompute threads.total_cost_usd from turn_usage.

CREATE TABLE IF NOT EXISTS turn_usage_backup_pre_delta AS
SELECT * FROM turn_usage;

CREATE TEMP TABLE claude_usage_deltas ON COMMIT DROP AS
WITH claude_rows AS (
    SELECT b.id, b.thread_id, b.created_at,
        b.input_tokens, b.output_tokens, b.cache_read_tokens, b.cache_write_tokens, b.cost_usd
    FROM turn_usage b
    JOIN turns t ON t.id = b.turn_id
    WHERE t.harness = 'claude-code'
      AND b.cost_usd > 0
),
ordered AS (
    SELECT r.*,
        LAG(r.input_tokens)       OVER w AS prev_input,
        LAG(r.output_tokens)      OVER w AS prev_output,
        LAG(r.cache_read_tokens)  OVER w AS prev_cache_read,
        LAG(r.cache_write_tokens) OVER w AS prev_cache_write,
        LAG(r.cost_usd)           OVER w AS prev_cost
    FROM claude_rows r
    WINDOW w AS (PARTITION BY r.thread_id ORDER BY r.created_at, r.id)
)
SELECT id, thread_id,
    input_tokens - prev_input             AS input_tokens,
    output_tokens - prev_output           AS output_tokens,
    cache_read_tokens - prev_cache_read   AS cache_read_tokens,
    cache_write_tokens - prev_cache_write AS cache_write_tokens,
    cost_usd - prev_cost                  AS cost_usd
FROM ordered
WHERE prev_input IS NOT NULL
  AND input_tokens >= prev_input
  AND output_tokens >= prev_output
  AND cache_read_tokens >= prev_cache_read
  AND cache_write_tokens >= prev_cache_write
  AND cost_usd >= prev_cost;

UPDATE turn_usage u
SET input_tokens = d.input_tokens,
    output_tokens = d.output_tokens,
    cache_read_tokens = d.cache_read_tokens,
    cache_write_tokens = d.cache_write_tokens,
    total_tokens = d.input_tokens + d.output_tokens + d.cache_read_tokens + d.cache_write_tokens,
    cost_usd = d.cost_usd
FROM claude_usage_deltas d
WHERE u.id = d.id;

-- Context % on claude-code rows was computed from cumulative totals and pinned at 100%.
UPDATE turn_usage u
SET context_used_percent = NULL
FROM turns t
WHERE t.id = u.turn_id
  AND t.harness = 'claude-code'
  AND u.context_used_percent >= 100;

-- Thread totals and the cached last usage follow the corrected rows.
WITH affected AS (
    SELECT DISTINCT u.thread_id
    FROM turn_usage u
    JOIN turns t ON t.id = u.turn_id
    WHERE t.harness = 'claude-code'
)
UPDATE threads th
SET total_cost_usd = COALESCE((SELECT SUM(u.cost_usd) FROM turn_usage u WHERE u.thread_id = th.id), 0),
    last_usage = COALESCE((
        SELECT jsonb_strip_nulls(jsonb_build_object(
            'inputTokens', u.input_tokens,
            'outputTokens', u.output_tokens,
            'cacheReadTokens', u.cache_read_tokens,
            'cacheWriteTokens', u.cache_write_tokens,
            'reasoningTokens', u.reasoning_tokens,
            'totalTokens', u.total_tokens,
            'costUsd', u.cost_usd,
            'contextUsedPercent', u.context_used_percent,
            'contextWindow', u.context_window
        ))
        FROM turn_usage u
        WHERE u.thread_id = th.id
        ORDER BY u.created_at DESC, u.id DESC
        LIMIT 1
    ), th.last_usage)
FROM affected a
WHERE th.id = a.thread_id;
