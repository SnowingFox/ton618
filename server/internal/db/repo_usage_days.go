package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// KnowsTimeZone reports whether Postgres can count days in a time zone. It has its own list of them.
func (d *DB) KnowsTimeZone(ctx context.Context, name string) bool {
	var at time.Time
	err := d.pool.QueryRow(ctx, `SELECT now() AT TIME ZONE $1::text`, name).Scan(&at)
	var refused *pgconn.PgError
	return !errors.As(err, &refused) || refused.Code != "22023" // any other error is for the query that needs the zone
}

// usageByDay is what the turns of QueryUsageAnalyticsForUser used on each calendar day of loc. Days without a turn are in it
// when the range has both ends and is no longer than a year.
func (d *DB) usageByDay(ctx context.Context, workspaceID, viewerUserID string, fromTime, toTime *time.Time, harness string, loc *time.Location) ([]protocol.UsageDailyPoint, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT
			TO_CHAR(u.created_at AT TIME ZONE $6::text, 'YYYY-MM-DD') AS day,
			COALESCE(SUM(u.total_tokens), 0) AS total_tokens,
			COALESCE(SUM(u.input_tokens), 0) AS input_tokens,
			COALESCE(SUM(u.output_tokens), 0) AS output_tokens,
			COALESCE(SUM(u.cache_read_tokens + u.cache_write_tokens), 0) AS cache_tokens,
			COALESCE(SUM(u.cost_usd), 0) AS cost_usd,
			COUNT(DISTINCT u.turn_id) AS turns
		FROM turn_usage u
		INNER JOIN turns tr ON tr.id = u.turn_id
		INNER JOIN threads th ON th.id = u.thread_id
		WHERE th.workspace_id = $1
			AND `+visibleUsageSQL("$5")+`
			AND ($2::timestamptz IS NULL OR u.created_at >= $2)
			AND ($3::timestamptz IS NULL OR u.created_at <= $3)
			AND ($4 = '' OR tr.harness = $4)
		GROUP BY day
		ORDER BY day ASC
	`, workspaceID, fromTime, toTime, harness, viewerUserID, loc.String())
	if err != nil {
		return nil, fmt.Errorf("query daily usage: %w", err)
	}
	defer rows.Close()
	used := make([]protocol.UsageDailyPoint, 0)
	var most int64
	for rows.Next() {
		var pt protocol.UsageDailyPoint
		if err := rows.Scan(&pt.Day, &pt.TotalTokens, &pt.InputTokens, &pt.OutputTokens, &pt.CacheTokens, &pt.CostUSD, &pt.Turns); err != nil {
			return nil, fmt.Errorf("scan daily usage: %w", err)
		}
		most = max(most, pt.TotalTokens)
		used = append(used, pt)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate daily usage: %w", err)
	}
	out := used
	if days := daysOfRange(fromTime, toTime, loc); days != nil {
		byDay := make(map[string]protocol.UsageDailyPoint, len(used))
		for _, pt := range used {
			byDay[pt.Day] = pt
		}
		out = make([]protocol.UsageDailyPoint, len(days))
		for i, day := range days {
			out[i] = byDay[day]
			out[i].Day = day
		}
	}
	for i := range out {
		out[i].Intensity = computeUsageIntensity(out[i].TotalTokens, most)
	}
	return out, nil
}

// daysOfRange are the calendar days of loc from the first moment of a range to its last one. nil: the range is open, or longer than a year.
func daysOfRange(fromTime, toTime *time.Time, loc *time.Location) []string {
	if fromTime == nil || toTime == nil {
		return nil
	}
	first, last := fromTime.In(loc), toTime.In(loc)
	noClock := func(t time.Time) time.Time { return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC) }
	days := make([]string, 0, 32)
	for d := noClock(first); !d.After(noClock(last)); d = d.AddDate(0, 0, 1) {
		if days = append(days, d.Format(time.DateOnly)); len(days) > 366 {
			return nil
		}
	}
	return days
}
