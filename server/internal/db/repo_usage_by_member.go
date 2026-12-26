package db

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// memberOfTurn is who a turn counts for: who sent it, else who made its thread.
const memberOfTurn = `COALESCE(NULLIF(tr.user_id, ''), th.created_by_user_id, '')`

// usageFilterSQL keeps the turns of a harness and of a member; an empty value keeps all.
func usageFilterSQL(harness, member string) string {
	return `(` + harness + ` = '' OR tr.harness = ` + harness + `) AND (` + member + ` = '' OR ` + memberOfTurn + ` = ` + member + `)`
}

// UsageByMember is what each person's turns used, for the same turns as QueryUsageAnalyticsForUser: a turn belongs to who
// sent it, else to who made its thread. The key is empty for a turn of nobody.
func (d *DB) UsageByMember(ctx context.Context, workspaceID, viewerUserID string, fromTime, toTime *time.Time, harnessFilter string) ([]protocol.UsageBreakdownRow, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	rows, err := d.pool.Query(ctx, `
		SELECT
			`+memberOfTurn+` AS member,
			COALESCE(MAX(NULLIF(us.name, '')), MAX(NULLIF(us.email, '')), ''),
			COALESCE(SUM(u.total_tokens), 0)::bigint,
			COALESCE(SUM(u.input_tokens), 0)::bigint,
			COALESCE(SUM(u.output_tokens), 0)::bigint,
			COALESCE(SUM(u.cache_read_tokens + u.cache_write_tokens), 0)::bigint,
			COUNT(DISTINCT u.turn_id),
			COUNT(DISTINCT u.thread_id),
			COALESCE(SUM(u.cost_usd), 0)
		FROM turn_usage u
		INNER JOIN turns tr ON tr.id = u.turn_id
		INNER JOIN threads th ON th.id = u.thread_id
		LEFT JOIN users us ON us.id = COALESCE(NULLIF(tr.user_id, ''), th.created_by_user_id)
		WHERE th.workspace_id = $1
			AND `+visibleUsageSQL("$5")+`
			AND ($2::timestamptz IS NULL OR u.created_at >= $2)
			AND ($3::timestamptz IS NULL OR u.created_at < $3)
			AND ($4 = '' OR tr.harness = $4)
		GROUP BY member
		ORDER BY COUNT(DISTINCT u.turn_id) DESC, member`, workspaceID, fromTime, toTime, harnessFilter, viewerUserID)
	if err != nil {
		return nil, fmt.Errorf("query usage by member: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (r protocol.UsageBreakdownRow, err error) {
		err = row.Scan(&r.Key, &r.Label, &r.Tokens, &r.InputTokens, &r.OutputTokens, &r.CacheTokens, &r.Turns, &r.Sessions, &r.CostUSD)
		return r, err
	})
	if err != nil {
		return nil, fmt.Errorf("query usage by member: %w", err)
	}
	return out, nil
}
