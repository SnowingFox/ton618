package db

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func listTurnUsageForTurns(ctx context.Context, q rowQuerier, threadID string, turnIDs []string) ([]protocol.TurnUsage, error) {
	if len(turnIDs) == 0 {
		return []protocol.TurnUsage{}, nil
	}
	rows, err := q.Query(ctx, `
		SELECT id, turn_id, thread_id, provider, model_key,
			input_tokens, output_tokens, cache_read_tokens, cache_write_tokens,
			reasoning_tokens, total_tokens, cost_usd, context_used_percent, context_used_tokens, context_window
		FROM turn_usage
		WHERE thread_id = $1 AND turn_id = ANY($2)
		ORDER BY created_at ASC
	`, threadID, turnIDs)
	if err != nil {
		return nil, fmt.Errorf("list turn usage for turns: %w", err)
	}
	defer rows.Close()
	out := make([]protocol.TurnUsage, 0, len(turnIDs))
	for rows.Next() {
		var u protocol.TurnUsage
		if err := rows.Scan(
			&u.ID, &u.TurnID, &u.ThreadID, &u.Provider, &u.ModelKey,
			&u.InputTokens, &u.OutputTokens, &u.CacheReadTokens, &u.CacheWriteTokens,
			&u.ReasoningTokens, &u.TotalTokens, &u.CostUSD, &u.ContextUsedPercent, &u.ContextUsedTokens, &u.ContextWindow,
		); err != nil {
			return nil, fmt.Errorf("scan turn usage: %w", err)
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func getThreadUsageSummary(ctx context.Context, q rowQuerier, threadID string, thread protocol.Thread, totalTurns int) (*protocol.ThreadUsageSummary, error) {
	fallbackModel := strings.TrimSpace(thread.ModelKey)
	rows, err := q.Query(ctx, `
		SELECT
			COALESCE(NULLIF(TRIM(t.model_key), ''), NULLIF(TRIM(u.model_key), ''), $2) AS model_key,
			COALESCE(MAX(NULLIF(TRIM(t.route_id), '')), '') AS route_id,
			COUNT(u.id) AS usage_turns,
			COALESCE(SUM(u.input_tokens), 0) AS input_tokens,
			COALESCE(SUM(u.output_tokens), 0) AS output_tokens,
			COALESCE(SUM(u.cache_read_tokens), 0) AS cache_read_tokens,
			COALESCE(SUM(u.cache_write_tokens), 0) AS cache_write_tokens,
			COALESCE(SUM(u.reasoning_tokens), 0) AS reasoning_tokens,
			COALESCE(SUM(
				CASE
					WHEN u.total_tokens > 0 THEN u.total_tokens
					ELSE u.input_tokens + u.output_tokens + u.cache_read_tokens + u.cache_write_tokens
				END
			), 0) AS total_tokens,
			COALESCE(SUM(u.cost_usd), 0) AS cost_usd
		FROM turns t
		LEFT JOIN turn_usage u ON u.turn_id = t.id
		WHERE t.thread_id = $1 AND u.id IS NOT NULL
		GROUP BY COALESCE(NULLIF(TRIM(t.model_key), ''), NULLIF(TRIM(u.model_key), ''), $2)
		ORDER BY total_tokens DESC, cost_usd DESC, model_key ASC
	`, threadID, fallbackModel)
	if err != nil {
		return nil, fmt.Errorf("summarize thread usage: %w", err)
	}
	defer rows.Close()

	summary := &protocol.ThreadUsageSummary{
		TurnCount: totalTurns,
	}
	turnsWithUsage := 0
	for rows.Next() {
		var (
			modelKey, routeID                                 string
			usageTurns                                        int
			inTok, outTok, cacheRead, cacheWrite, reason, tot int64
			costUSD                                           float64
		)
		if err := rows.Scan(
			&modelKey, &routeID, &usageTurns,
			&inTok, &outTok, &cacheRead, &cacheWrite, &reason, &tot, &costUSD,
		); err != nil {
			return nil, fmt.Errorf("scan thread usage summary: %w", err)
		}
		turnsWithUsage += usageTurns
		summary.InputTokens += int(inTok)
		summary.OutputTokens += int(outTok)
		summary.CacheReadTokens += int(cacheRead)
		summary.CacheWriteTokens += int(cacheWrite)
		summary.ReasoningTokens += int(reason)
		summary.TotalTokens += int(tot)
		summary.TotalCostUSD += costUSD
		if modelKey != "" {
			summary.ByModel = append(summary.ByModel, protocol.ThreadModelUsageSummary{
				ModelKey:    modelKey,
				RouteID:     routeID,
				TotalTokens: int(tot),
				CostUSD:     costUSD,
				TurnCount:   usageTurns,
			})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	if turnsWithUsage == 0 && thread.LastUsage != nil {
		lu := thread.LastUsage
		tot := lu.TotalTokens
		if tot <= 0 {
			tot = lu.InputTokens + lu.OutputTokens + lu.CacheReadTokens + lu.CacheWriteTokens
		}
		summary.InputTokens = int(lu.InputTokens)
		summary.OutputTokens = int(lu.OutputTokens)
		summary.CacheReadTokens = int(lu.CacheReadTokens)
		summary.CacheWriteTokens = int(lu.CacheWriteTokens)
		summary.ReasoningTokens = int(lu.ReasoningTokens)
		summary.TotalTokens = int(tot)
		summary.TotalCostUSD = lu.CostUSD
		if fallbackModel != "" && (summary.TotalTokens > 0 || summary.TotalCostUSD > 0 || thread.TotalCostUSD > 0) {
			tc := totalTurns
			if tc <= 0 {
				tc = 1
			}
			cost := summary.TotalCostUSD
			if thread.TotalCostUSD > cost {
				cost = thread.TotalCostUSD
			}
			summary.ByModel = []protocol.ThreadModelUsageSummary{{
				ModelKey:    fallbackModel,
				RouteID:     strings.TrimSpace(thread.RouteID),
				TotalTokens: summary.TotalTokens,
				CostUSD:     cost,
				TurnCount:   tc,
			}}
		}
	}
	if thread.TotalCostUSD > summary.TotalCostUSD {
		summary.TotalCostUSD = thread.TotalCostUSD
	}
	return summary, nil
}

// UsagePriceFunc prices aggregated token counters of modelKey at a list price (USD), ok=false
// when the model is unpriced.
type UsagePriceFunc func(modelKey string, c protocol.UsageCounters) (float64, bool)

// ThreadUsageSummaries aggregates turn_usage across every turn of each thread in ids,
// grouped by model, including turns of archived threads. Rows whose recorded cost is zero
// (harnesses that report tokens but no cost, e.g. Codex) are priced with price when given.
// WorkedMs sums the finished turns' durations and RunningSince is the running turn's start.
// Threads with none of these are absent from the map.
func (d *DB) ThreadUsageSummaries(ctx context.Context, ids []string, price UsagePriceFunc) (map[string]*protocol.ThreadUsageSummary, error) {
	out := make(map[string]*protocol.ThreadUsageSummary, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := d.pool.Query(ctx, `
		SELECT
			u.thread_id,
			COALESCE(NULLIF(TRIM(t.model_key), ''), NULLIF(TRIM(u.model_key), ''), NULLIF(TRIM(th.model_key), ''), '') AS model_key,
			COALESCE(MAX(NULLIF(TRIM(t.route_id), '')), '') AS route_id,
			COUNT(u.id) AS usage_turns,
			COALESCE(SUM(u.input_tokens), 0),
			COALESCE(SUM(u.output_tokens), 0),
			COALESCE(SUM(u.cache_read_tokens), 0),
			COALESCE(SUM(u.cache_write_tokens), 0),
			COALESCE(SUM(u.reasoning_tokens), 0),
			COALESCE(SUM(CASE WHEN u.total_tokens > 0 THEN u.total_tokens
				ELSE u.input_tokens + u.output_tokens + u.cache_read_tokens + u.cache_write_tokens END), 0),
			COALESCE(SUM(u.cost_usd), 0)
		FROM turn_usage u
		JOIN turns t ON t.id = u.turn_id
		JOIN threads th ON th.id = u.thread_id
		WHERE u.thread_id = ANY($1)
		GROUP BY 1, 2
		ORDER BY 1, 10 DESC, 11 DESC, 2 ASC
	`, ids)
	if err != nil {
		return nil, fmt.Errorf("summarize crew usage: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var threadID, modelKey, routeID string
		var turns int
		var inTok, outTok, cacheRead, cacheWrite, reasoning, total int64
		var cost float64
		if err := rows.Scan(&threadID, &modelKey, &routeID, &turns,
			&inTok, &outTok, &cacheRead, &cacheWrite, &reasoning, &total, &cost); err != nil {
			return nil, fmt.Errorf("scan crew usage summary: %w", err)
		}
		if cost == 0 && modelKey != "" && price != nil {
			if priced, ok := price(modelKey, protocol.UsageCounters{
				Input: inTok, Output: outTok, CacheRead: cacheRead, CacheWrite: cacheWrite,
			}); ok {
				cost = priced
			}
		}
		sum := out[threadID]
		if sum == nil {
			sum = &protocol.ThreadUsageSummary{}
			out[threadID] = sum
		}
		sum.InputTokens += int(inTok)
		sum.OutputTokens += int(outTok)
		sum.CacheReadTokens += int(cacheRead)
		sum.CacheWriteTokens += int(cacheWrite)
		sum.ReasoningTokens += int(reasoning)
		sum.TotalTokens += int(total)
		sum.TotalCostUSD += cost
		sum.TurnCount += turns
		if modelKey != "" {
			sum.ByModel = append(sum.ByModel, protocol.ThreadModelUsageSummary{
				ModelKey:    modelKey,
				RouteID:     routeID,
				TotalTokens: int(total),
				CostUSD:     cost,
				TurnCount:   turns,
			})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()

	// Time worked: the finished turns' recorded durations (a cancelled turn without one counts
	// from its start to completion), plus when the running turn started so clients can tick it.
	// Threads that worked but logged no usage still get a summary.
	worked, err := d.pool.Query(ctx, `
		SELECT thread_id,
			COALESCE(SUM(COALESCE(duration_ms,
				CASE WHEN completed_at IS NOT NULL
					THEN (EXTRACT(EPOCH FROM (completed_at - started_at)) * 1000)::BIGINT END))
				FILTER (WHERE status IN ('completed', 'failed', 'cancelled')), 0),
			MAX(started_at) FILTER (WHERE status = 'running')
		FROM turns
		WHERE thread_id = ANY($1)
		GROUP BY thread_id
	`, ids)
	if err != nil {
		return nil, fmt.Errorf("summarize crew time worked: %w", err)
	}
	defer worked.Close()
	for worked.Next() {
		var threadID string
		var ms int64
		var runningSince *time.Time
		if err := worked.Scan(&threadID, &ms, &runningSince); err != nil {
			return nil, fmt.Errorf("scan crew time worked: %w", err)
		}
		if ms <= 0 && runningSince == nil {
			continue
		}
		sum := out[threadID]
		if sum == nil {
			sum = &protocol.ThreadUsageSummary{}
			out[threadID] = sum
		}
		if ms > 0 {
			sum.WorkedMs = ms
		}
		if runningSince != nil {
			sum.RunningSince = runningSince.UTC().Format(time.RFC3339Nano)
		}
	}
	if err := worked.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
