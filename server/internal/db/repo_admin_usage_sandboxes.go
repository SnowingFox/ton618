package db

import (
	"context"
	"fmt"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func (d *DB) fillAdminSandboxes(
	ctx context.Context,
	q AdminUsageQuery,
	totals *protocol.AdminUsageTotals,
	ensurePerson func(id, name, avatar string) *adminPersonAcc,
	ensureDay func(day string) *protocol.AdminUsageDay,
) error {
	liveRows, err := d.pool.Query(ctx, `
		SELECT
			COALESCE(s.owner_user_id, '') AS uid,
			COALESCE(MAX(NULLIF(us.name, '')), '') AS uname,
			COALESCE(MAX(NULLIF(us.avatar_url, '')), '') AS uavatar,
			COALESCE(MAX(NULLIF(w.name, '')), '') AS wname,
			COUNT(*) FILTER (WHERE s.state IN ('requested','creating','running','pausing','resuming'))::int AS running_cnt,
			COUNT(*) FILTER (WHERE s.state = 'paused')::int AS paused_cnt,
			COALESCE(SUM(s.memory_mb) FILTER (WHERE s.state IN ('requested','creating','running','pausing','resuming')), 0)::int AS live_mb
		FROM cloud_sandboxes s
		LEFT JOIN users us ON us.id = NULLIF(s.owner_user_id, '')
		LEFT JOIN workspaces w ON w.id = s.workspace_id
		WHERE s.kind = 'thread' AND NOT s.spare
			AND s.state NOT IN ('killed', 'failed')
			AND ($1 = '' OR s.workspace_id = $1)
		GROUP BY 1
	`, q.WorkspaceID)
	if err != nil {
		return fmt.Errorf("admin live sandboxes: %w", err)
	}
	defer liveRows.Close()
	for liveRows.Next() {
		var uid, uname, uavatar, wname string
		var running, paused, liveMB int
		if err := liveRows.Scan(&uid, &uname, &uavatar, &wname, &running, &paused, &liveMB); err != nil {
			return fmt.Errorf("scan admin live sandboxes: %w", err)
		}
		totals.RunningSandboxes += running
		totals.PausedSandboxes += paused
		totals.LiveMemoryMB += liveMB
		if uid != "" && (running > 0 || paused > 0) {
			p := ensurePerson(uid, uname, uavatar)
			p.runningSandboxes += running
			p.pausedSandboxes += paused
			if p.workspaceName == "" && wname != "" {
				p.workspaceName = wname
			}
		}
	}
	if err := liveRows.Err(); err != nil {
		return fmt.Errorf("iterate admin live sandboxes: %w", err)
	}

	cRows, err := d.pool.Query(ctx, `
		SELECT
			TO_CHAR(l.created_at AT TIME ZONE $4::text, 'YYYY-MM-DD') AS day,
			COALESCE(NULLIF(s.owner_user_id, ''), NULLIF(l.user_id, ''), '') AS uid,
			COALESCE(MAX(NULLIF(us.name, '')), '') AS uname,
			COALESCE(MAX(NULLIF(us.avatar_url, '')), '') AS uavatar,
			COALESCE(MAX(NULLIF(w.name, '')), '') AS wname,
			COALESCE(SUM((l.quantity->>'seconds')::bigint), 0)::bigint AS secs,
			COALESCE(SUM((l.quantity->>'costMicros')::bigint), 0)::bigint AS micros,
			MAX(l.created_at) AS last_at
		FROM billing_ledger l
		JOIN cloud_sandboxes s ON s.id = l.machine_id AND s.kind = 'thread'
		LEFT JOIN users us ON us.id = COALESCE(NULLIF(s.owner_user_id, ''), NULLIF(l.user_id, ''))
		LEFT JOIN workspaces w ON w.id = l.workspace_id
		WHERE ($1 = '' OR l.workspace_id = $1)
			AND ($2::timestamptz IS NULL OR l.created_at >= $2)
			AND l.created_at < $3
			AND l.entry_type = 'sandbox_time'
			AND l.quantity ? 'seconds'
		GROUP BY 1, 2
	`, q.WorkspaceID, q.From, q.To.UTC(), q.Location.String())
	if err != nil {
		return fmt.Errorf("admin cloud sandbox usage: %w", err)
	}
	defer cRows.Close()
	var totalSecs, totalMicros int64
	for cRows.Next() {
		var day, uid, uname, uavatar, wname string
		var secs, micros int64
		var lastAt time.Time
		if err := cRows.Scan(&day, &uid, &uname, &uavatar, &wname, &secs, &micros, &lastAt); err != nil {
			return fmt.Errorf("scan admin cloud sandbox usage: %w", err)
		}
		totalSecs += secs
		totalMicros += micros
		pt := ensureDay(day)
		pt.CloudMinutes += float64(secs) / 60.0
		if uid != "" {
			p := ensurePerson(uid, uname, uavatar)
			p.cloudSeconds += secs
			p.cloudCostMicros += micros
			p.touch(lastAt)
			if p.workspaceName == "" && wname != "" {
				p.workspaceName = wname
			}
		}
	}
	if err := cRows.Err(); err != nil {
		return fmt.Errorf("iterate admin cloud sandbox usage: %w", err)
	}
	totals.CloudMinutes = float64(totalSecs) / 60.0
	totals.CloudCostUSD = float64(totalMicros) / 1e6
	return nil
}
