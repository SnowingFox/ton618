package db

import (
	"context"
	"fmt"
	"time"
)

// CloudSandboxDay is what one sandbox used on one calendar day.
type CloudSandboxDay struct {
	Date                                          string // YYYY-MM-DD in the asked time zone
	SandboxID                                     string
	ThreadID, ThreadCode, ThreadTitle             string // empty when the viewer can't open the thread
	VCPU, MemoryMB                                int
	Seconds                                       int64
	UnitSeconds, FreeUnitSeconds, PlanUnitSeconds int64
	Micros                                        int64
	Last                                          time.Time
}

// CloudSandboxDays is the metered sandbox time in [from, to) by day and sandbox.
func (d *DB) CloudSandboxDays(ctx context.Context, workspaceID, viewerUserID string, from, to time.Time, tz string) ([]CloudSandboxDay, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT to_char(l.created_at AT TIME ZONE $5, 'YYYY-MM-DD'), l.machine_id, COALESCE(th.id, ''), COALESCE(MAX(th.code), ''), COALESCE(MAX(th.title), ''),
			COALESCE((quantity->>'vcpu')::int, 0), COALESCE((quantity->>'memoryMb')::int, 0),
			COALESCE(SUM((quantity->>'seconds')::bigint), 0)::bigint,
			COALESCE(SUM((quantity->>'unitSeconds')::bigint), 0)::bigint,
			COALESCE(SUM((quantity->>'freeUnitSeconds')::bigint), 0)::bigint,
			COALESCE(SUM((quantity->>'includedUnitSeconds')::bigint), 0)::bigint,
			COALESCE(SUM((quantity->>'costMicros')::bigint), 0)::bigint,
			MAX(l.created_at)
		FROM billing_ledger l
		LEFT JOIN threads th ON th.id = NULLIF(l.thread_id, '')
			AND ($2 = '' OR th.visibility = 'workspace' OR th.created_by_user_id = $2 OR $2 = ANY(th.editor_user_ids))
		WHERE l.workspace_id = $1 AND l.created_at >= $3 AND l.created_at < $4
			AND l.entry_type = 'sandbox_time' AND quantity ? 'seconds'
		GROUP BY 1, 2, th.id, 6, 7
		ORDER BY 1, 2
	`, workspaceID, viewerUserID, from.UTC(), to.UTC(), tz)
	if err != nil {
		return nil, fmt.Errorf("cloud usage by sandbox: %w", err)
	}
	defer rows.Close()
	var out []CloudSandboxDay
	for rows.Next() {
		var r CloudSandboxDay
		if err := rows.Scan(&r.Date, &r.SandboxID, &r.ThreadID, &r.ThreadCode, &r.ThreadTitle, &r.VCPU, &r.MemoryMB,
			&r.Seconds, &r.UnitSeconds, &r.FreeUnitSeconds, &r.PlanUnitSeconds, &r.Micros, &r.Last); err != nil {
			return nil, fmt.Errorf("scan cloud usage of a sandbox: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// CloudMemoryChange is by how much the memory of what runs changed at a moment.
type CloudMemoryChange struct {
	At time.Time
	MB int
}

// CloudMemoryChanges are those in the time that was metered in [from, to). The windows of one run follow each other
// without a gap, so only its beginning and its end are left.
func (d *DB) CloudMemoryChanges(ctx context.Context, workspaceID string, from, to time.Time) ([]CloudMemoryChange, error) {
	rows, err := d.pool.Query(ctx, `
		WITH windows AS (
			SELECT COALESCE((quantity->>'to')::timestamptz, created_at) AS ends, (quantity->>'seconds')::bigint AS seconds,
				COALESCE((quantity->>'memoryMb')::int, 0) AS mb
			FROM billing_ledger
			WHERE workspace_id = $1 AND created_at >= $2 AND created_at < $3 AND entry_type = 'sandbox_time' AND quantity ? 'seconds'
		)
		SELECT at, SUM(mb)::int FROM (
			SELECT ends - make_interval(secs => seconds) AS at, mb FROM windows
			UNION ALL SELECT ends, -mb FROM windows
		) c GROUP BY at HAVING SUM(mb) <> 0 ORDER BY at
	`, workspaceID, from.UTC(), to.UTC())
	if err != nil {
		return nil, fmt.Errorf("cloud memory over time: %w", err)
	}
	defer rows.Close()
	var out []CloudMemoryChange
	for rows.Next() {
		var c CloudMemoryChange
		if err := rows.Scan(&c.At, &c.MB); err != nil {
			return nil, fmt.Errorf("scan cloud memory: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
