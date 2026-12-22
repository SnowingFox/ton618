package db

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// CloudEndPermit is why a sandbox's disk may be deleted (cloud_sandboxes.end_permit, TON-362).
type CloudEndPermit string

const (
	CloudPermitUnused CloudEndPermit = "unused" // nobody ever used it
	CloudPermitPerson CloudEndPermit = "person" // a person chose to delete it without saving
	CloudPermitDate   CloudEndPermit = "date"   // keep_until is reached
	CloudPermitGone   CloudEndPermit = "gone"   // the provider no longer has it: nothing is deleted
)

// ErrCloudNoPermit: the sandbox was used and nothing allows its deletion. It is kept.
var ErrCloudNoPermit = errors.New("the sandbox has work that is only there")

// MarkCloudSandboxUsed counts one use of a running sandbox, before the use begins. It changes the row's
// version, so an end that was decided before is refused. The date is counted again from the next pause,
// unless a failed save set it. ErrConflict: it is not running any more.
func (d *DB) MarkCloudSandboxUsed(ctx context.Context, id string) (CloudSandboxRow, error) {
	tag, err := d.pool.Exec(ctx, `UPDATE cloud_sandboxes SET use_count = use_count + 1, state_version = state_version + 1, updated_at = NOW(),
		keep_until = CASE WHEN state_reason = 'not_pushed' THEN keep_until END
		WHERE id = $1 AND state = 'running'`, id)
	if err != nil {
		return CloudSandboxRow{}, fmt.Errorf("mark cloud sandbox used: %w", err)
	}
	r, err := d.GetCloudSandbox(ctx, id)
	if err != nil {
		return r, err
	}
	if tag.RowsAffected() == 0 {
		return r, fmt.Errorf("%w: sandbox is %s", ErrConflict, r.State)
	}
	return r, nil
}

// PermitCloudSandboxEnd is the only way to 'killing', or to 'killed' for a sandbox the provider no longer
// has. It checks the permit against the row as it is now and stores it with the state, so what comes
// after can rely on it. expectVersion < 0 accepts any version (a person's choice).
func (d *DB) PermitCloudSandboxEnd(ctx context.Context, id string, expectVersion int64, permit CloudEndPermit, patch CloudSandboxPatch, ev *CloudEventRow) (CloudSandboxRow, error) {
	to := protocol.CloudSandboxKilling
	if permit == CloudPermitGone {
		to = protocol.CloudSandboxKilled
	}
	return d.transitionCloudSandbox(ctx, id, expectVersion, to, patch, ev, func(ctx context.Context, tx pgx.Tx) error {
		var ok bool
		err := tx.QueryRow(ctx, `UPDATE cloud_sandboxes SET end_permit = $2, end_permit_ref = provider_ref, end_permit_use = use_count
			WHERE id = $1 RETURNING CASE $2
				WHEN 'unused' THEN use_count = 0
				WHEN 'date' THEN keep_until IS NOT NULL AND keep_until <= clock_timestamp()
				ELSE $2 IN ('person', 'gone') END`, id, string(permit)).Scan(&ok)
		if err != nil {
			return fmt.Errorf("store end permit: %w", err)
		}
		if !ok {
			return ErrCloudNoPermit
		}
		return nil
	})
}
