package db

import (
	"context"
	"errors"
	"fmt"
	"time"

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
	CloudPermitMoved  CloudEndPermit = "moved"  // the last of the threads that shared it has moved out, right after everything on it was saved
	// CloudPermitReplaced: it was created with older settings, and everything in it was saved right before. A new one takes its place.
	CloudPermitReplaced CloudEndPermit = "replaced"
	CloudPermitGone     CloudEndPermit = "gone" // the provider no longer has it: nothing is deleted
)

// ErrCloudNoPermit: the sandbox was used and nothing allows its deletion. It is kept.
var ErrCloudNoPermit = errors.New("the sandbox has work that is only there")

// cloudGuardError names the refusals of the guard of migration 100.
func cloudGuardError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "PT409":
			return ErrCloudNoPermit
		case "PT411":
			return fmt.Errorf("%w: the sandbox is not running", ErrConflict)
		}
	}
	return err
}

// CloudDiskUse is a disk as somebody saw it: the row, how often it was used by then, and the number of the failure that
// left work unsaved (0 = none). A person's decision is about exactly that. The provider's own name for a disk is not
// unique, so nothing here uses it.
type CloudDiskUse struct {
	ID      string
	Use     int64
	Failure int64
}

// Covers reports whether a decision about seen still holds for the disk as it is now. It does when what was unsaved is
// saved by now.
func (seen CloudDiskUse) Covers(now CloudDiskUse) bool {
	return seen.ID == now.ID && seen.Use == now.Use && (now.Failure == 0 || now.Failure == seen.Failure)
}

// Disk is what a person sees and decides about.
func (s CloudSandboxRow) Disk() CloudDiskUse {
	return CloudDiskUse{ID: s.ID, Use: s.UseCount, Failure: s.SaveFailure}
}

// UseCloudSandbox counts one use that is not a turn, before it begins (a turn takes a hold: TakeCloudHold). ErrConflict:
// it does not run, or a pause or its end has begun.
func (d *DB) UseCloudSandbox(ctx context.Context, id string) (CloudSandboxRow, error) {
	tag, err := d.pool.Exec(ctx, `UPDATE cloud_sandboxes s SET use_count = use_count + 1, last_used_at = clock_timestamp(),
		last_active_at = CASE WHEN `+cloudHolder+` = '' THEN clock_timestamp() ELSE last_active_at END,
		state_version = state_version + 1, updated_at = NOW()
		WHERE id = $1 AND state = 'running' AND copy_op = 0`, id)
	if err != nil {
		return CloudSandboxRow{}, fmt.Errorf("use cloud sandbox: %w", cloudGuardError(err))
	}
	r, err := d.GetCloudSandbox(ctx, id)
	if err == nil && tag.RowsAffected() == 0 {
		if err = fmt.Errorf("%w: sandbox is %s", ErrConflict, r.State); r.AwakeAfterCopy() {
			err = ErrCloudAwakeAfterCopy
		}
	}
	return r, err
}

// UseCloudSandboxAlone is UseCloudSandbox while no turn holds the sandbox, on any server, decided on the locked row. A turn that
// starts later counts a use of its own, so whoever has this one sees that.
func (d *DB) UseCloudSandboxAlone(ctx context.Context, id string) (CloudSandboxRow, error) {
	now := time.Now().UTC()
	return d.transitionCloudSandbox(ctx, id, -1, "", CloudSandboxPatch{LastActiveAt: &now}, nil, func(ctx context.Context, tx pgx.Tx) error {
		var free, awake bool
		err := tx.QueryRow(ctx, `SELECT s.state = 'running' AND NOT COALESCE(s.op_until > clock_timestamp(), FALSE) AND `+cloudHolder+` = '', s.copy_op <> 0 FROM cloud_sandboxes s WHERE s.id = $1`, id).Scan(&free, &awake)
		if err == nil && !free {
			err = fmt.Errorf("%w: the sandbox is in use", ErrConflict)
		} else if err == nil && awake {
			err = ErrCloudAwakeAfterCopy
		}
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE cloud_sandboxes SET use_count = use_count + 1, last_used_at = clock_timestamp() WHERE id = $1`, id)
		return cloudGuardError(err)
	})
}

// ClaimCloudAgent lets this server replace the agent of a running sandbox, for that long. Decided on the locked row,
// like a hold: while the claim is open no turn gets one, and nobody gets the claim while a turn holds the sandbox, on
// this server or another. ErrConflict: a turn holds it, somebody else has the claim, or work is being published from it.
func (d *DB) ClaimCloudAgent(ctx context.Context, id string, takes time.Duration) (CloudSandboxRow, error) {
	return d.transitionCloudSandbox(ctx, id, -1, "", CloudSandboxPatch{ClaimFor: &takes}, nil, func(ctx context.Context, tx pgx.Tx) error {
		var free bool
		err := tx.QueryRow(ctx, `SELECT s.state = 'running' AND COALESCE(s.op_until <= clock_timestamp(), TRUE) AND NOT `+cloudPublishes+` AND `+cloudHolder+` = ''
			FROM cloud_sandboxes s WHERE s.id = $1`, id).Scan(&free)
		if err == nil && !free {
			err = fmt.Errorf("%w: the sandbox is in use", ErrConflict)
		}
		return err
	})
}

// PermitCloudSandboxEnd is the only way to 'killing', or to 'killed' for a sandbox the provider no longer
// has. It checks the permit against the row as it is now and stores it with the state, so what comes after
// can rely on it. confirmed is what a person decided about. expectVersion < 0 accepts any version.
func (d *DB) PermitCloudSandboxEnd(ctx context.Context, id string, expectVersion int64, permit CloudEndPermit, confirmed CloudDiskUse, patch CloudSandboxPatch, ev *CloudEventRow) (CloudSandboxRow, error) {
	to := protocol.CloudSandboxKilling
	if permit == CloudPermitGone {
		to = protocol.CloudSandboxKilled
	}
	return d.transitionCloudSandbox(ctx, id, expectVersion, to, patch, ev, storePermit(id, permit, confirmed))
}

// storePermit is the one check of a permit. It runs in the transaction that ends the sandbox, on its locked row.
func storePermit(id string, permit CloudEndPermit, confirmed CloudDiskUse) func(context.Context, pgx.Tx) error {
	return func(ctx context.Context, tx pgx.Tx) error {
		var ok bool
		err := tx.QueryRow(ctx, `WITH was AS (SELECT spare AS nobodys FROM cloud_sandboxes WHERE id = $1)
			UPDATE cloud_sandboxes s SET end_permit = $2, end_permit_use = use_count, end_permit_failure = `+cloudSaveFailure+`, spare = TRUE
			FROM was WHERE s.id = $1 RETURNING COALESCE(CASE $2
				WHEN 'gone' THEN TRUE
				WHEN 'unused' THEN use_count = 0
				WHEN 'person' THEN use_count = 0 OR (s.id = $3 AND use_count = $4 AND `+cloudSaveFailure+` IN (0, $5))
				WHEN 'date' THEN NOT nobodys AND `+cloudDate+` <= clock_timestamp() AND `+cloudHolder+` = '' AND save_use = use_count
					AND NOT COALESCE(op_until > clock_timestamp(), FALSE)
					AND ((save_outcome = 'waits' AND warned_at <= clock_timestamp() - make_interval(secs => $6::float8)) -- no save could work (TON-505)
						OR (COALESCE(save_until >= clock_timestamp() - INTERVAL '5 minutes', FALSE) -- right after a save (TON-467)
							AND (save_outcome = 'saved' OR (save_outcome = 'refused' AND warned_at <= clock_timestamp() - make_interval(secs => $6::float8) AND NOT `+cloudRefusalOld+`))))
				WHEN 'moved' THEN NOT nobodys AND state = 'running' AND thread_id = '' AND `+cloudHolder+` = '' AND NOT `+cloudPublishes+`
					AND NOT COALESCE(op_until > clock_timestamp(), FALSE) AND save_outcome = 'saved' AND save_use = use_count
					AND COALESCE(save_until >= clock_timestamp() - INTERVAL '5 minutes', FALSE)
					AND EXISTS (SELECT 1 FROM cloud_sandbox_members m WHERE m.sandbox_id = s.id)
					AND NOT EXISTS (SELECT 1 FROM cloud_sandbox_members m WHERE m.sandbox_id = s.id AND m.saved_at IS NULL)
				WHEN 'replaced' THEN NOT nobodys AND state = 'running' AND kind = 'thread' AND settings_version < $7 AND `+cloudHolder+` = '' AND NOT `+cloudPublishes+`
					AND NOT COALESCE(op_until > clock_timestamp(), FALSE) AND save_outcome = 'saved' AND save_use = use_count
					AND COALESCE(save_until >= clock_timestamp() - INTERVAL '5 minutes', FALSE)
					AND NOT EXISTS (SELECT 1 FROM cloud_sandbox_members m WHERE m.sandbox_id = s.id)
				END, FALSE)`, id, string(permit), confirmed.ID, confirmed.Use, confirmed.Failure, CloudWarnTime.Seconds(), CloudSettingsNow).Scan(&ok)
		if err != nil {
			return fmt.Errorf("store end permit: %w", err)
		}
		if !ok {
			return ErrCloudNoPermit
		}
		return nil
	}
}
