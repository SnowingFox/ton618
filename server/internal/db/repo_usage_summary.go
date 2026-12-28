package db

import (
	"context"
	"fmt"
	"time"
)

// UsageSummaryTurnRow is one group of turn_usage rows for the usage summary: one UTC hour ×
// model × route × member × private flag.
type UsageSummaryTurnRow struct {
	Hour             time.Time
	ModelKey         string
	RouteID          string
	UserID           string
	UserName         string
	Private          bool
	InputTokens      int64
	OutputTokens     int64
	CacheReadTokens  int64
	CacheWriteTokens int64
	TotalTokens      int64
}

// UsageSummaryCreditRow is one group of credit-drawing ledger rows (model_usage and machine_time
// entries paid from included model credits or balance): one UTC hour × entry type × model ×
// member × private flag. Micros is what the group drew, positive.
type UsageSummaryCreditRow struct {
	Hour      time.Time
	EntryType string
	ModelKey  string
	UserID    string
	UserName  string
	Private   bool
	Micros    int64
}

// UsageSummaryTurns sums turn usage in [from, to) for the workspace by UTC hour, model, route,
// member and private flag. Like QueryUsageAnalyticsForUser, other members' private threads are
// left out when viewerUserID is set.
func (d *DB) UsageSummaryTurns(ctx context.Context, workspaceID, viewerUserID string, from, to time.Time) ([]UsageSummaryTurnRow, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	rows, err := d.pool.Query(ctx, `
		SELECT
			date_trunc('hour', u.created_at AT TIME ZONE 'UTC') AS hour,
			u.model_key,
			u.route_id,
			u.user_id,
			COALESCE(MAX(NULLIF(us.name, '')), MAX(NULLIF(us.email, '')), '') AS user_name,
			u.private,
			COALESCE(SUM(u.input_tokens), 0)::bigint,
			COALESCE(SUM(u.output_tokens), 0)::bigint,
			COALESCE(SUM(u.cache_read_tokens), 0)::bigint,
			COALESCE(SUM(u.cache_write_tokens), 0)::bigint,
			COALESCE(SUM(GREATEST(u.total_tokens,
				u.input_tokens + u.output_tokens + u.cache_read_tokens + u.cache_write_tokens)), 0)::bigint
		FROM `+everyUsage+` u
		LEFT JOIN users us ON us.id = u.user_id
		WHERE u.workspace_id = $1
			AND `+visibleUsageSQL("$4")+`
			AND u.created_at >= $2 AND u.created_at < $3
		GROUP BY 1, 2, 3, 4, 6
		ORDER BY 1
	`, workspaceID, from.UTC(), to.UTC(), viewerUserID)
	if err != nil {
		return nil, fmt.Errorf("usage summary turns: %w", err)
	}
	defer rows.Close()
	out := make([]UsageSummaryTurnRow, 0)
	for rows.Next() {
		var r UsageSummaryTurnRow
		if err := rows.Scan(&r.Hour, &r.ModelKey, &r.RouteID, &r.UserID, &r.UserName, &r.Private,
			&r.InputTokens, &r.OutputTokens, &r.CacheReadTokens, &r.CacheWriteTokens, &r.TotalTokens); err != nil {
			return nil, fmt.Errorf("scan usage summary turns: %w", err)
		}
		r.Hour = time.Date(r.Hour.Year(), r.Hour.Month(), r.Hour.Day(), r.Hour.Hour(), 0, 0, 0, time.UTC)
		out = append(out, r)
	}
	return out, rows.Err()
}

// UsageSummaryCredits sums what model usage and machine time drew from workspace credits
// (included model credits and balance) in [from, to), by UTC hour, entry type, model, member and
// private flag. Credits are workspace billing, so every thread counts (like /api/billing/usage);
// rows carry amounts only, never thread titles.
func (d *DB) UsageSummaryCredits(ctx context.Context, workspaceID string, from, to time.Time) ([]UsageSummaryCreditRow, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT
			date_trunc('hour', l.created_at AT TIME ZONE 'UTC') AS hour,
			l.entry_type,
			l.model_key,
			COALESCE(NULLIF(l.user_id, ''), NULLIF(th.created_by_user_id, ''), '') AS user_id,
			COALESCE(MAX(NULLIF(us.name, '')), MAX(NULLIF(us.email, '')), '') AS user_name,
			COALESCE(th.private, FALSE) AS private,
			COALESCE(SUM(-l.amount_micros), 0)::bigint
		FROM billing_ledger l
		LEFT JOIN `+everyThread+` th ON th.id = NULLIF(l.thread_id, '')
		LEFT JOIN users us ON us.id = COALESCE(NULLIF(l.user_id, ''), th.created_by_user_id)
		WHERE l.workspace_id = $1 AND l.created_at >= $2 AND l.created_at < $3
			AND l.entry_type IN ('model_usage', 'machine_time')
			AND l.source IN ('included_model', 'balance')
			AND l.amount_micros < 0
		GROUP BY 1, 2, 3, 4, 6
		ORDER BY 1
	`, workspaceID, from.UTC(), to.UTC())
	if err != nil {
		return nil, fmt.Errorf("usage summary credits: %w", err)
	}
	defer rows.Close()
	out := make([]UsageSummaryCreditRow, 0)
	for rows.Next() {
		var r UsageSummaryCreditRow
		if err := rows.Scan(&r.Hour, &r.EntryType, &r.ModelKey, &r.UserID, &r.UserName, &r.Private, &r.Micros); err != nil {
			return nil, fmt.Errorf("scan usage summary credits: %w", err)
		}
		r.Hour = time.Date(r.Hour.Year(), r.Hour.Month(), r.Hour.Day(), r.Hour.Hour(), 0, 0, 0, time.UTC)
		out = append(out, r)
	}
	return out, rows.Err()
}
