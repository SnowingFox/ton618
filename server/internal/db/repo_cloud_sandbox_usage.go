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
	ThreadID                                      string
	VCPU, MemoryMB                                int
	Seconds                                       int64
	UnitSeconds, FreeUnitSeconds, PlanUnitSeconds int64
	Micros                                        int64
	Last                                          time.Time
}

// CloudSandboxDays is the metered time of a person's own sandboxes in [from, to) by day and sandbox. Nobody has the ones
// of an empty id.
func (d *DB) CloudSandboxDays(ctx context.Context, workspaceID, ownerUserID string, from, to time.Time, tz string) ([]CloudSandboxDay, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT to_char(l.created_at AT TIME ZONE $5, 'YYYY-MM-DD'), l.machine_id, l.thread_id,
			COALESCE((quantity->>'vcpu')::int, 0), COALESCE((quantity->>'memoryMb')::int, 0),
			COALESCE(SUM((quantity->>'seconds')::bigint), 0)::bigint,
			COALESCE(SUM((quantity->>'unitSeconds')::bigint), 0)::bigint,
			COALESCE(SUM((quantity->>'freeUnitSeconds')::bigint), 0)::bigint,
			COALESCE(SUM((quantity->>'includedUnitSeconds')::bigint), 0)::bigint,
			COALESCE(SUM((quantity->>'costMicros')::bigint), 0)::bigint,
			MAX(l.created_at)
		FROM billing_ledger l
		JOIN cloud_sandboxes s ON s.id = l.machine_id AND s.kind = 'thread' AND s.owner_user_id = $2 AND $2 <> ''
		WHERE l.workspace_id = $1 AND l.created_at >= $3 AND l.created_at < $4
			AND l.entry_type = 'sandbox_time' AND quantity ? 'seconds'
		GROUP BY 1, 2, 3, 4, 5
		ORDER BY 1, 2
	`, workspaceID, ownerUserID, from.UTC(), to.UTC(), tz)
	if err != nil {
		return nil, fmt.Errorf("cloud usage by sandbox: %w", err)
	}
	defer rows.Close()
	var out []CloudSandboxDay
	for rows.Next() {
		var r CloudSandboxDay
		if err := rows.Scan(&r.Date, &r.SandboxID, &r.ThreadID, &r.VCPU, &r.MemoryMB,
			&r.Seconds, &r.UnitSeconds, &r.FreeUnitSeconds, &r.PlanUnitSeconds, &r.Micros, &r.Last); err != nil {
			return nil, fmt.Errorf("scan cloud usage of a sandbox: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// CloudMemoryChange is by how much the memory of what a person runs changed at a moment.
type CloudMemoryChange struct {
	At time.Time
	MB int
}

// CloudMemoryChanges are those in the time that was metered in [from, to). The windows of one run follow each other
// without a gap, so only its beginning and its end are left.
func (d *DB) CloudMemoryChanges(ctx context.Context, workspaceID, ownerUserID string, from, to time.Time) ([]CloudMemoryChange, error) {
	rows, err := d.pool.Query(ctx, `
		WITH windows AS (
			SELECT COALESCE((quantity->>'to')::timestamptz, l.created_at) AS ends, (quantity->>'seconds')::bigint AS seconds,
				COALESCE((quantity->>'memoryMb')::int, 0) AS mb
			FROM billing_ledger l
			JOIN cloud_sandboxes s ON s.id = l.machine_id AND s.kind = 'thread' AND s.owner_user_id = $2 AND $2 <> ''
			WHERE l.workspace_id = $1 AND l.created_at >= $3 AND l.created_at < $4 AND l.entry_type = 'sandbox_time' AND quantity ? 'seconds'
		)
		SELECT at, SUM(mb)::int FROM (
			SELECT ends - make_interval(secs => seconds) AS at, mb FROM windows
			UNION ALL SELECT ends, -mb FROM windows
		) c GROUP BY at HAVING SUM(mb) <> 0 ORDER BY at
	`, workspaceID, ownerUserID, from.UTC(), to.UTC())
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

// CountOwnCloudSandboxesStarted counts those of a person that were created or woken in [from, to).
func (d *DB) CountOwnCloudSandboxesStarted(ctx context.Context, workspaceID, ownerUserID string, from, to time.Time) (n int, err error) {
	err = d.pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM cloud_sandboxes s
		WHERE s.workspace_id = $1 AND s.owner_user_id = $2 AND $2 <> '' AND s.kind = 'thread'
			AND s.requested_at < $4 AND (s.ended_at IS NULL OR s.ended_at >= $3)
			AND EXISTS (
				SELECT 1 FROM cloud_sandbox_events e
				WHERE e.sandbox_id = s.id AND e.type IN ('created', 'resumed') AND e.at >= $3 AND e.at < $4
			)
	`, workspaceID, ownerUserID, from.UTC(), to.UTC()).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count a person's cloud sandboxes: %w", err)
	}
	return n, nil
}
