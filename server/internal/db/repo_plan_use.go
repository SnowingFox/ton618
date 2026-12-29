package db

import (
	"context"
	"fmt"
)

// WorkspacePlanUse is what a workspace uses now of what its plan limits (TON-621).
type WorkspacePlanUse struct {
	MemoryMB      int64 // of its running and starting sandboxes
	DriveBytes    int64
	SnapshotBytes int64
	Waiting       int // threads that wait for a sandbox
}

// cloudPlanRuns says that a row counts against the memory of a plan: like cloudOwnRuns, and not on a service of the workspace's
// own, which has its own limit.
const cloudPlanRuns = `(` + cloudOwnRuns + ` AND NOT EXISTS (SELECT 1 FROM cloud_services o WHERE o.id = cloud_sandboxes.service_id AND o.workspace_id <> ''))`

func (d *DB) WorkspacePlanUse(ctx context.Context, workspaceID string) (u WorkspacePlanUse, err error) {
	if u.DriveBytes, err = d.WorkspaceDriveUsedBytes(ctx, workspaceID); err != nil {
		return u, fmt.Errorf("read plan use: %w", err)
	}
	if err = d.pool.QueryRow(ctx, `SELECT
			(SELECT COALESCE(SUM(memory_mb), 0) FROM cloud_sandboxes WHERE workspace_id = $1 AND `+cloudPlanRuns+`),
			(SELECT COALESCE(SUM(snapshot_bytes), 0) FROM cloud_snapshots WHERE workspace_id = $1 AND snapshot_ref <> ''),
			(SELECT COUNT(*) FROM cloud_place_queue WHERE workspace_id = $1)`, workspaceID).Scan(&u.MemoryMB, &u.SnapshotBytes, &u.Waiting); err != nil {
		return u, fmt.Errorf("read plan use: %w", err)
	}
	return u, nil
}
