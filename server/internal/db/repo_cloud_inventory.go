package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// CloudDisk is a sandbox that a provider has and no live row names.
type CloudDisk struct {
	ServiceID, Provider, Ref string
	Running                  bool
	StartedAt                time.Time
	// From its metadata: the row it was made for, and for whom.
	SandboxID, WorkspaceID, ThreadID, Kind string
	// NewID and NewRequestID name the row, when it needs one of its own.
	NewID, NewRequestID string
}

// KeepCloudDisk gives a disk its one row, so that it counts, is listed and can only end with a permit (TON-362).
// The row is spare: no thread uses it. That is the row it was made for, when that one names this disk or none, else
// a new one. A disk that somebody may have used counts as used. ErrConflict: a live row has it, also when that row
// belongs to another service entry for the same provider account (TON-421).
func (d *DB) KeepCloudDisk(ctx context.Context, disk CloudDisk) (CloudSandboxRow, error) {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return CloudSandboxRow{}, err
	}
	defer tx.Rollback(ctx)
	state := protocol.CloudSandboxPaused
	if disk.Running {
		state = protocol.CloudSandboxRunning
	}
	var theirs bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM cloud_sandboxes WHERE id = $1 AND service_id NOT IN ($2, '')
		AND provider_ref IN ($3, '') AND state NOT IN ('killed', 'failed'))`, disk.SandboxID, disk.ServiceID, disk.Ref).Scan(&theirs); err != nil {
		return CloudSandboxRow{}, err
	}
	if theirs { // it lives in this disk, or still waits for it
		return CloudSandboxRow{}, fmt.Errorf("%w: sandbox %s of another service has this disk", ErrConflict, disk.SandboxID)
	}
	var id, ref, cur string
	var spare bool
	err = tx.QueryRow(ctx, `SELECT id, provider_ref, state, spare FROM cloud_sandboxes
		WHERE (service_id = $1 AND provider_ref = $2) OR (id = $3 AND provider_ref = '' AND service_id IN ($1, ''))
		ORDER BY provider_ref DESC LIMIT 1 FOR UPDATE`, disk.ServiceID, disk.Ref, disk.SandboxID).Scan(&id, &ref, &cur, &spare)
	// Nobody works in a snapshot build or a connection test. Any other disk may be somebody's, also one of a kind that
	// this version does not know.
	nobodys := disk.Kind == string(protocol.CloudSandboxKindPrebuild) || disk.Kind == string(protocol.CloudSandboxKindTest)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		id = disk.NewID
		kind, use := string(protocol.CloudSandboxKindThread), 1
		if nobodys {
			kind, use = disk.Kind, 0
		}
		_, err = tx.Exec(ctx, `INSERT INTO cloud_sandboxes (id, request_id, workspace_id, kind, thread_id, provider, service_id, provider_ref,
				state, use_count, spare, requested_at, started_at, last_running_at, expires_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,TRUE,$11,$11,$11,clock_timestamp())`,
			id, disk.NewRequestID, disk.WorkspaceID, kind, disk.ThreadID, disk.Provider, disk.ServiceID, disk.Ref, string(state), use, nonZeroTime(disk.StartedAt))
	case err != nil:
		return CloudSandboxRow{}, err
	case ref != "" && cur != string(protocol.CloudSandboxKilled) && cur != string(protocol.CloudSandboxFailed):
		return CloudSandboxRow{}, fmt.Errorf("%w: sandbox %s has this disk", ErrConflict, id)
	default:
		// Its row ended although the disk is there, or never learned about it. Nobody knows when it ran since: that is not billed.
		_, err = tx.Exec(ctx, `UPDATE cloud_sandboxes SET provider_ref = $2, service_id = $3, provider = $4, state = $5, spare = TRUE,
				use_count = CASE WHEN $6::boolean OR provider_ref = $2 THEN use_count ELSE GREATEST(use_count, 1) END,
				end_permit = '', end_permit_use = 0, end_permit_failure = 0, ended_at = NULL, end_reason = '', op_until = NULL, metered_unknown = TRUE,
				expires_at = clock_timestamp(), state_version = state_version + 1, updated_at = NOW()
			WHERE id = $1`, id, disk.Ref, disk.ServiceID, disk.Provider, string(state), nobodys)
	}
	if err != nil {
		return CloudSandboxRow{}, fmt.Errorf("keep cloud disk: %w", err)
	}
	if err := insertCloudEvent(ctx, tx, CloudEventRow{SandboxID: id, WorkspaceID: disk.WorkspaceID, Type: protocol.CloudEventUpdated, ToState: string(state),
		ServiceID: disk.ServiceID, ActorKind: protocol.CloudActorSystem, Reason: "found", Data: map[string]any{"provider_ref": disk.Ref, "kind": disk.Kind}}); err != nil {
		return CloudSandboxRow{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return CloudSandboxRow{}, err
	}
	return d.GetCloudSandbox(ctx, id)
}
