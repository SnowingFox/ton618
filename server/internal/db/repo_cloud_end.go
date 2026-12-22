package db

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// CloudEndPermit is why a sandbox's disk may be deleted (cloud_sandboxes.end_permit, TON-362).
type CloudEndPermit string

const (
	CloudPermitUnused CloudEndPermit = "unused" // nobody ever used it
	CloudPermitPerson CloudEndPermit = "person" // a person chose to delete exactly this disk and use
	CloudPermitDate   CloudEndPermit = "date"   // its date has passed, and so has its last save
	CloudPermitGone   CloudEndPermit = "gone"   // the provider no longer has it: nothing is deleted
)

var (
	// ErrCloudNoPermit: the sandbox was used and nothing allows its deletion. It is kept.
	ErrCloudNoPermit = errors.New("the sandbox has work that is only there")
	// ErrCloudPastDate: nothing new starts in a sandbox after its date.
	ErrCloudPastDate = errors.New("the sandbox is past its date")
)

// cloudGuardError names the refusals of the guard of migration 100.
func cloudGuardError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "PT409":
			return ErrCloudNoPermit
		case "PT410":
			return ErrCloudPastDate
		case "PT411":
			return fmt.Errorf("%w: the sandbox is not running", ErrConflict)
		}
	}
	return err
}

// CloudDiskUse is a disk as somebody saw it. A person's decision is about exactly that.
type CloudDiskUse struct {
	Ref string
	Use int64
}

// UseCloudSandbox counts one use, before it begins, and gives holder the lease when nobody has it ("" = no
// lease). Both happen or neither. ErrConflict: it does not run, or a pause has begun. ErrCloudPastDate.
func (d *DB) UseCloudSandbox(ctx context.Context, id, holder string) (CloudSandboxRow, error) {
	tag, err := d.pool.Exec(ctx, `UPDATE cloud_sandboxes SET use_count = use_count + 1, last_used_at = clock_timestamp(),
		last_active_at = CASE WHEN busy_holder = '' THEN clock_timestamp() ELSE last_active_at END,
		busy_holder = CASE WHEN busy_holder = '' THEN $2 ELSE busy_holder END, state_version = state_version + 1, updated_at = NOW()
		WHERE id = $1 AND state = 'running'`, id, holder)
	if err != nil {
		return CloudSandboxRow{}, fmt.Errorf("use cloud sandbox: %w", cloudGuardError(err))
	}
	r, err := d.GetCloudSandbox(ctx, id)
	if err == nil && tag.RowsAffected() == 0 {
		err = fmt.Errorf("%w: sandbox is %s", ErrConflict, r.State)
	}
	return r, err
}

// PermitCloudSandboxEnd is the only way to 'killing', or to 'killed' for a sandbox the provider no longer
// has. It checks the permit against the row as it is now and stores it with the state, so what comes after
// can rely on it. confirmed is what a person decided about. expectVersion < 0 accepts any version.
func (d *DB) PermitCloudSandboxEnd(ctx context.Context, id string, expectVersion int64, permit CloudEndPermit, confirmed CloudDiskUse, patch CloudSandboxPatch, ev *CloudEventRow) (CloudSandboxRow, error) {
	to := protocol.CloudSandboxKilling
	if permit == CloudPermitGone {
		to = protocol.CloudSandboxKilled
	}
	return d.transitionCloudSandbox(ctx, id, expectVersion, to, patch, ev, func(ctx context.Context, tx pgx.Tx) error {
		var ok bool
		err := tx.QueryRow(ctx, `WITH was AS (SELECT spare AS nobodys FROM cloud_sandboxes WHERE id = $1)
			UPDATE cloud_sandboxes SET end_permit = $2, end_permit_ref = provider_ref, end_permit_use = use_count, spare = TRUE
			FROM was WHERE id = $1 RETURNING COALESCE(CASE $2
				WHEN 'gone' THEN TRUE
				WHEN 'unused' THEN use_count = 0
				WHEN 'person' THEN use_count = 0 OR (provider_ref = $3 AND use_count = $4)
				WHEN 'date' THEN NOT nobodys AND keep_until <= clock_timestamp() AND busy_holder = '' AND save_use = use_count
					AND NOT COALESCE(op_until > clock_timestamp(), FALSE)
					AND (save_outcome = 'saved' OR (save_outcome = 'refused' AND warned_at IS NOT NULL))
				END, FALSE)`, id, string(permit), confirmed.Ref, confirmed.Use).Scan(&ok)
		if err != nil {
			return fmt.Errorf("store end permit: %w", err)
		}
		if !ok {
			return ErrCloudNoPermit
		}
		return nil
	})
}
