package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// When a paused sandbox is started to copy its disk (TON-362), who stops that, and when it is tried again. The copies
// themselves are in repo_cloud_saves.go.

// CloudCopyTries is how many copies of the work of one use may fail.
const CloudCopyTries = 4

// CloudCopyClaim is how long a copy keeps others out after its last sign of life (KeepCloudCopy). It is enough for the pause
// at its end.
const CloudCopyClaim = 3 * time.Minute

// ShownState is the state for everybody who doesn't copy the disk: such a sandbox sleeps, and it wakes when somebody needs it.
// So does one that a copy left running: it takes none of its person's places, and they ask for one like for a wake.
func (r CloudSandboxRow) ShownState() protocol.CloudSandboxState {
	if r.Copying() || r.AwakeAfterCopy() {
		return protocol.CloudSandboxPaused
	}
	return r.State
}

// Copying: the server started this sandbox only to copy its disk. Nobody gets in, and for everybody else it still sleeps.
func (r CloudSandboxRow) Copying() bool {
	return r.State == protocol.CloudSandboxResuming && r.OpOpen && r.CopyOp == r.OpSeq
}

// CopyLeft: a copy started this sandbox, and its server is gone or got no answer to the last pause. It stays so until the
// sandbox sleeps: only the next wake takes the mark away.
func (r CloudSandboxRow) CopyLeft() bool {
	return r.State == protocol.CloudSandboxResuming && !r.OpOpen && r.CopyOp != 0
}

// cloudCopying is Copying for table cloud_sandboxes.
const cloudCopying = `(state = 'resuming' AND copy_op = op_seq AND COALESCE(op_until > clock_timestamp(), FALSE))`

// cloudCopyWanted: the used sandbox s sleeps, and something may have changed its disk since its last copy. A wake is enough for
// that: programs may have gone on. The copy itself finds out, and ends early when nothing has changed.
const cloudCopyWanted = `s.state = 'paused' AND s.kind = 'thread' AND s.use_count > 0 AND NOT s.spare AND s.thread_id <> '' AND s.provider_ref <> ''
	AND NOT EXISTS (SELECT 1 FROM cloud_saves c WHERE c.sandbox_id = s.id AND c.state = 'kept' AND c.op_seq = s.op_seq AND c.use_count = s.use_count)`

// CloudCopyDue is the sandbox that has waited longest for a copy of its disk, at one of services: it has slept for at least
// rest, something may have changed the disk since the last copy, its limits allow another one, and no try of it waits. Shortly
// before its date (within) it is left to the last save. skip: not these. ErrNotFound: there is none.
func (d *DB) CloudCopyDue(ctx context.Context, services, skip []string, rest, within time.Duration, l CloudCopyLimits) (CloudSandboxRow, error) {
	return d.scanCloudSandbox(d.pool.QueryRow(ctx, `SELECT `+cloudSandboxCols+cloudSandboxFrom+`
		WHERE `+cloudCopyWanted+` AND NOT s.unavailable AND `+fmt.Sprintf(cloudCopiesFree, 6, 7, 8)+`
			AND s.service_id = ANY($1) AND s.id <> ALL($5) AND s.paused_at <= clock_timestamp() - make_interval(secs => $2::float8)
			AND `+cloudDate+` > clock_timestamp() + make_interval(secs => $3::float8)
			AND (s.copy_use <> s.use_count OR (s.copy_fails < $4 AND COALESCE(s.copy_next <= clock_timestamp(), TRUE)))
			AND NOT `+cloudPublishes+` AND NOT EXISTS (SELECT 1 FROM cloud_sandbox_members m WHERE m.sandbox_id = s.id AND m.deleted_at IS NOT NULL)
		ORDER BY s.paused_at LIMIT 1`, services, rest.Seconds(), within.Seconds(), CloudCopyTries, skip, l.Runs, l.Gap.Seconds(), l.spent(l.PerSandbox)))
}

// AdmitCloudCopy is AdmitResumeCloudSandbox for a copy of the disk of r, which has to sleep exactly as it was read: nothing woke
// it since, also without a use. CopyFor of the outcome is how long the copy may work; EndCloudCopyRun ends that. ErrCloudCopyLimit:
// the day has no time left for it.
func (d *DB) AdmitCloudCopy(ctx context.Context, r CloudSandboxRow, svc CloudServiceAdmission, limits CloudLimits, copies CloudCopyLimits) (CloudAdmissionOutcome, error) {
	return d.admitWake(ctx, r.ID, r.StateVersion, r.WorkspaceID, svc, limits, CloudEventRow{}, &copies)
}

// admitCopyTx says no when a sandbox that is locked does not simply sleep.
func admitCopyTx(ctx context.Context, tx pgx.Tx, id string) error {
	var free bool
	err := tx.QueryRow(ctx, `SELECT s.state = 'paused' AND NOT s.spare AND NOT COALESCE(s.op_until > clock_timestamp(), FALSE) AND NOT `+cloudPublishes+` AND `+cloudHolder+` = ''
		FROM cloud_sandboxes s WHERE s.id = $1`, id).Scan(&free)
	if err == nil && !free {
		err = ErrCloudStateConflict
	}
	return err
}

// cloudCopyBegins notes the claim that a wake takes (op_seq + 1) as the one of a copy, and counts the try.
const cloudCopyBegins = `copy_op = op_seq + 1, copy_fails = CASE WHEN copy_use = use_count THEN copy_fails + 1 ELSE 1 END, copy_use = use_count, copy_next = NULL`

// AwakeAfterCopy: a copy started this sandbox, and it runs on because the provider refused the pause after it. The next pass
// pauses it. Until then it is nobody's run: whoever needs it takes it over first (TakeOverCloudCopy).
func (r CloudSandboxRow) AwakeAfterCopy() bool {
	return r.State == protocol.CloudSandboxRunning && r.CopyOp != 0
}

// ErrCloudAwakeAfterCopy refuses a use of such a sandbox that nobody has taken over.
var ErrCloudAwakeAfterCopy = fmt.Errorf("%w: a copy left the sandbox running, and nobody has asked for a place for it", ErrConflict)

// TakeOverCloudCopy makes a sandbox that is AwakeAfterCopy the run of its person: it takes one of their places, and their time
// begins now. full: they have none left, and nothing has changed. Its place in the workspace and at the service is taken already.
// Any other sandbox stays as it is.
func (d *DB) TakeOverCloudCopy(ctx context.Context, id string, limits CloudLimits) (r CloudSandboxRow, full *CloudPlace, err error) {
	err = pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		var person, workspace string // they never change
		if err := tx.QueryRow(ctx, `SELECT CASE WHEN kind = 'thread' THEN owner_user_id ELSE '' END, workspace_id FROM cloud_sandboxes WHERE id = $1`, id).Scan(&person, &workspace); err != nil {
			return mapNotFound(err)
		}
		if limits.PlanMemoryMB > 0 {
			if err := lockCloudWorkspaceTx(ctx, tx, workspace); err != nil {
				return err
			}
		}
		limited := person != "" && (limits.PersonRunning > 0 || limits.PersonMemoryMB > 0)
		if limited { // before the row, like every admission
			if err := lockCloudPersonTx(ctx, tx, person); err != nil {
				return err
			}
		}
		var awake bool
		var memory int
		if err := tx.QueryRow(ctx, `SELECT state = 'running' AND copy_op <> 0, memory_mb FROM cloud_sandboxes WHERE id = $1 FOR UPDATE`, id).Scan(&awake, &memory); err != nil {
			return mapNotFound(err)
		}
		if !awake {
			return nil
		}
		if limited {
			var n, mb int
			if err := tx.QueryRow(ctx, `SELECT COUNT(*), COALESCE(SUM(memory_mb), 0) FROM cloud_sandboxes WHERE owner_user_id = $1 AND id <> $2 AND `+cloudOwnRuns, person, id).Scan(&n, &mb); err != nil {
				return err
			}
			if full = fullPlace(protocol.CloudPlacePerson, n, limits.PersonRunning, mb, limits.PersonMemoryMB, memory); full != nil {
				return nil
			}
		}
		if limits.PlanMemoryMB > 0 {
			var mb int
			if err := tx.QueryRow(ctx, `SELECT COALESCE(SUM(memory_mb), 0) FROM cloud_sandboxes WHERE workspace_id = $1 AND id <> $2 AND `+cloudPlanRuns, workspace, id).Scan(&mb); err != nil {
				return err
			}
			if full = planPlace(mb, limits.PlanMemoryMB, memory); full != nil {
				return nil
			}
		}
		_, err := tx.Exec(ctx, `UPDATE cloud_sandboxes SET metered_at = clock_timestamp(), copy_op = 0, state_version = state_version + 1, updated_at = NOW() WHERE id = $1`, id)
		return cloudGuardError(err)
	})
	if err != nil {
		return CloudSandboxRow{}, nil, fmt.Errorf("take over a cloud sandbox after a copy: %w", err)
	}
	r, err = d.GetCloudSandbox(ctx, id)
	return r, full, err
}

// StopCloudCopies asks for the end of the copy of one sandbox, or of all with "": somebody needs the sandbox, or its place. The
// server that makes it sees that (KeepCloudCopy). It returns the sandboxes that had one.
func (d *DB) StopCloudCopies(ctx context.Context, id string) ([]string, error) {
	rows, err := d.pool.Query(ctx, `UPDATE cloud_sandboxes SET copy_op = -op_seq, state_version = state_version + 1 WHERE ($1 = '' OR id = $1) AND `+cloudCopying+` RETURNING id`, id)
	if err != nil {
		return nil, fmt.Errorf("stop copies of cloud disks: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("stop copies of cloud disks: %w", err)
	}
	return ids, nil
}

// KeepCloudCopy is the sign of life of the copy under claim op. goesOn is false when somebody asked for its end, when the claim
// is lost, or when an operator holds new turns: a hold waits until no sandbox starts any more.
func (d *DB) KeepCloudCopy(ctx context.Context, id string, op int64) (goesOn bool, err error) {
	return d.renewCopyClaim(ctx, id, op, cloudCopying+` AND NOT EXISTS (SELECT 1 FROM turn_hold h WHERE h.id AND turn_hold_on(h))`)
}

// renewCopyClaim gives the claim op its full time again while it holds and rule does. It locks the row first: a time that is
// read while this waits for the lock is an old one.
func (d *DB) renewCopyClaim(ctx context.Context, id string, op int64, rule string) (renewed bool, err error) {
	err = pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT id FROM cloud_sandboxes WHERE id = $1 FOR UPDATE`, id).Scan(new(string)); err != nil {
			return mapNotFound(err)
		}
		tag, err := tx.Exec(ctx, `UPDATE cloud_sandboxes SET op_until = clock_timestamp() + make_interval(secs => $3::float8)
			WHERE id = $1 AND op_seq = $2 AND op_until > clock_timestamp() AND `+rule, id, op, CloudCopyClaim.Seconds())
		renewed = tag.RowsAffected() > 0
		return err
	})
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("is this copy still ours: %w", err)
	}
	return renewed, nil
}

// LastClaimOfCopy takes the time for the pause at the end of a copy, also of one that was stopped. ours is false when the claim
// op is lost: somebody else may have woken the sandbox since, and a pause would hit their work.
func (d *DB) LastClaimOfCopy(ctx context.Context, id string, op int64) (ours bool, err error) {
	return d.renewCopyClaim(ctx, id, op, `state = 'resuming'`)
}

// CloudCopyFailed says when the disk may be tried again. again <= 0: not before its next use. stopped: somebody ended it, so it
// was no failed try.
func (d *DB) CloudCopyFailed(ctx context.Context, id string, use int64, again time.Duration, stopped bool) error {
	_, err := d.pool.Exec(ctx, `UPDATE cloud_sandboxes SET copy_next = clock_timestamp() + make_interval(secs => $3::float8),
			copy_fails = CASE WHEN $4::boolean THEN GREATEST(copy_fails - 1, 0) WHEN $3::float8 <= 0 THEN $5 ELSE copy_fails END
		WHERE id = $1 AND copy_use = $2`, id, use, again.Seconds(), stopped, CloudCopyTries)
	if err != nil {
		return fmt.Errorf("note a failed copy of a cloud disk: %w", err)
	}
	return nil
}
