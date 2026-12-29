package db

import (
	"context"
	"fmt"
	"time"
)

// WorkspacePlanUse is what a workspace uses now of what its plan limits (TON-621).
type WorkspacePlanUse struct {
	MemoryMB      int64 // of its running and starting sandboxes
	DriveBytes    int64
	SnapshotBytes int64
	Waiting       int // threads that wait for a sandbox
	// SnapshotUnsized: a snapshot is stored whose size its provider doesn't say, so SnapshotBytes is too low.
	SnapshotUnsized bool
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
			(SELECT COUNT(*) FROM cloud_place_queue WHERE workspace_id = $1),
			EXISTS (SELECT 1 FROM cloud_snapshots WHERE workspace_id = $1 AND snapshot_ref <> '' AND snapshot_bytes = 0)`,
		workspaceID).Scan(&u.MemoryMB, &u.SnapshotBytes, &u.Waiting, &u.SnapshotUnsized); err != nil {
		return u, fmt.Errorf("read plan use: %w", err)
	}
	return u, nil
}

// BillingUse is all that was used, whoever paid for it, also what nobody paid for.
type BillingUse struct {
	UnitSeconds int64 // of machines and sandboxes, in seconds of 1 vCPU / 4 GiB
	ModelMicros int64 // of Official models, at list price
}

// BillingUseBetween reads it from the ledger. A sandbox's window has its seconds on one row only, and a model call its amounts
// spread over its rows, so both sums count everything once.
func (d *DB) BillingUseBetween(ctx context.Context, workspaceID string, from, to time.Time) (u BillingUse, err error) {
	if err = d.pool.QueryRow(ctx, `SELECT
			COALESCE(SUM(CASE entry_type WHEN 'machine_time' THEN machine_minutes * 60 WHEN 'sandbox_time' THEN COALESCE((quantity->>'unitSeconds')::bigint, 0) END), 0)::bigint,
			COALESCE(SUM(COALESCE((quantity->>'unbilledMicros')::bigint, 0) + COALESCE((quantity->>'freeMicros')::bigint, 0) - amount_micros) FILTER (WHERE entry_type = 'model_usage'), 0)::bigint
		FROM billing_ledger
		WHERE workspace_id = $1 AND created_at >= $2 AND created_at < $3 AND entry_type IN ('machine_time', 'sandbox_time', 'model_usage')`,
		workspaceID, from.UTC(), to.UTC()).Scan(&u.UnitSeconds, &u.ModelMicros); err != nil {
		return u, fmt.Errorf("read what was used: %w", err)
	}
	return u, nil
}

// BillingLedgerHasOthers reports whether the workspace ledger has an entry of another type than these.
func (d *DB) BillingLedgerHasOthers(ctx context.Context, workspaceID string, than []string) (exists bool, err error) {
	if err = d.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM billing_ledger WHERE workspace_id = $1 AND NOT entry_type = ANY($2::text[]))`, workspaceID, than).Scan(&exists); err != nil {
		return false, fmt.Errorf("look for ledger entries: %w", err)
	}
	return exists, nil
}
