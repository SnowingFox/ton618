package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// CloudSave is one stored copy of a sandbox's work (migration 113). Only a kept one was read back and checked.
type CloudSave struct {
	ID, WorkspaceID, ThreadID, SandboxID string
	Use, Op, Number                      int64
	Kept                                 bool
	Bytes                                int64
	SHA256                               string
	Complete                             bool
	Report                               CloudSaveReport
	CreatedAt                            time.Time
	CheckedAt                            *time.Time
}

// CloudSaveReport names what a save doesn't have.
type CloudSaveReport struct {
	NotSaved  []string `json:"notSaved,omitempty"`
	Doubts    []string `json:"doubts,omitempty"`
	Installed []string `json:"installed,omitempty"`
}

var (
	// ErrCloudSavesFull: with this save all of them would take more room than they may.
	ErrCloudSavesFull = errors.New("there is no room for another save")
	// ErrCloudSaveLate: the sandbox was used, woken or replaced since this attempt began, a newer attempt has begun, or its
	// time is over. Its result counts for nothing.
	ErrCloudSaveLate = errors.New("the sandbox has changed since this save began")
	// ErrCloudSaveShared: several threads worked on this disk (TON-430). A save belongs to one thread, and whoever reads that
	// one may not see the work of the others.
	ErrCloudSaveShared = errors.New("the sandbox has the work of several threads")
)

// lockCloudSaves lets one transaction at a time count the room that all saves take.
const lockCloudSaves = `SELECT pg_advisory_xact_lock(618000362)`

const cloudSaveCols = `id, workspace_id, thread_id, sandbox_id, use_count, op_seq, number, state = 'kept', bytes, sha256, complete, report, created_at, checked_at`

func scanCloudSave(row pgx.CollectableRow) (s CloudSave, err error) {
	var report []byte
	if err = row.Scan(&s.ID, &s.WorkspaceID, &s.ThreadID, &s.SandboxID, &s.Use, &s.Op, &s.Number, &s.Kept, &s.Bytes, &s.SHA256, &s.Complete, &report, &s.CreatedAt, &s.CheckedAt); err != nil {
		return s, err
	}
	return s, json.Unmarshal(report, &s.Report)
}

// BeginCloudSaveCopy gives an attempt its number and reserves room for it: as many bytes as a save may have, before the first
// one is written. r is the sandbox as the caller holds it: its use and its operation claim have to be the current ones. all
// is how much every save together may take.
func (d *DB) BeginCloudSaveCopy(ctx context.Context, id string, r CloudSandboxRow, bytes, all int64, takes time.Duration) (CloudSave, error) {
	var out CloudSave
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		// The thread before the sandbox, like a deletion. A deleted one gets no save.
		if err := tx.QueryRow(ctx, `SELECT id FROM threads WHERE id = $1 FOR UPDATE`, r.ThreadID).Scan(new(string)); err != nil {
			return mapNotFound(err)
		}
		if err := lockSavedSandbox(ctx, tx, r.ID, r.ThreadID, r.UseCount, r.OpSeq); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, lockCloudSaves); err != nil {
			return err
		}
		var taken int64
		if err := tx.QueryRow(ctx, `SELECT COALESCE(SUM(bytes), 0)::bigint FROM cloud_saves WHERE state = 'kept' OR storing_until > clock_timestamp()`).Scan(&taken); err != nil {
			return err
		}
		if taken+bytes > all {
			return ErrCloudSavesFull
		}
		var number int64
		if err := tx.QueryRow(ctx, `INSERT INTO cloud_save_numbers (thread_id, last) VALUES ($1, 1)
			ON CONFLICT (thread_id) DO UPDATE SET last = cloud_save_numbers.last + 1 RETURNING last`, r.ThreadID).Scan(&number); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `INSERT INTO cloud_saves (id, workspace_id, thread_id, project_id, owner_user_id, sandbox_id, use_count, op_seq, number, bytes, storing_until)
			SELECT $1, t.workspace_id, t.id, t.project_id, (SELECT u.id FROM users u WHERE u.id = $3), $2, $4, $5, $9, $6, clock_timestamp() + make_interval(secs => $7)
			FROM threads t WHERE t.id = $8 RETURNING `+cloudSaveCols, id, r.ID, r.OwnerUserID, r.UseCount, r.OpSeq, bytes, takes.Seconds(), r.ThreadID, number)
		if err != nil {
			return err
		}
		out, err = pgx.CollectExactlyOneRow(rows, scanCloudSave)
		return err
	})
	if err != nil {
		return CloudSave{}, fmt.Errorf("begin cloud save copy: %w", err)
	}
	return out, nil
}

// lockSavedSandbox locks a sandbox and fails unless it is still the thread's own, with this use and this claim. A spare one was
// replaced: what is on it is older than the work of the sandbox that took its place.
func lockSavedSandbox(ctx context.Context, tx pgx.Tx, id, thread string, use, op int64) error {
	// The lock first: a time that is read while this waits for it is an old one.
	if err := tx.QueryRow(ctx, `SELECT id FROM cloud_sandboxes WHERE id = $1 FOR UPDATE`, id).Scan(new(string)); errors.Is(err, pgx.ErrNoRows) {
		return ErrCloudSaveLate
	} else if err != nil {
		return err
	}
	var same bool
	err := tx.QueryRow(ctx, `SELECT thread_id = $2 AND NOT spare AND use_count = $3 AND op_seq = $4 AND COALESCE(op_until > clock_timestamp(), FALSE) AND state NOT IN ('killing', 'killed', 'failed')
		FROM cloud_sandboxes WHERE id = $1`, id, thread, use, op).Scan(&same)
	if err != nil {
		return err
	}
	if !same {
		return ErrCloudSaveLate
	}
	var shared bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM cloud_sandbox_members WHERE sandbox_id = $1)`, id).Scan(&shared); err != nil {
		return err
	}
	if shared {
		return ErrCloudSaveShared
	}
	return nil
}

// StageCloudSave notes that the file of s was read back and checked. It is not a save of the thread yet: its sandbox still runs,
// and what it had before stays. It keeps its room and its deadline.
func (d *DB) StageCloudSave(ctx context.Context, s CloudSave) error {
	report, err := json.Marshal(s.Report)
	if err != nil {
		return err
	}
	err = pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if err := lockCloudSave(ctx, tx, s); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE cloud_saves SET state = 'staged', bytes = $2, sha256 = $3, complete = $4, report = $5, checked_at = clock_timestamp()
			WHERE id = $1 AND state = 'storing' AND $2 <= bytes`, s.ID, s.Bytes, s.SHA256, s.Complete, report)
		if err == nil && tag.RowsAffected() == 0 {
			err = ErrCloudSaveLate
		}
		return err
	})
	if err != nil {
		return fmt.Errorf("stage cloud save: %w", err)
	}
	return nil
}

// lockCloudSave locks the thread, the sandbox and the attempt s, and fails unless s is the newest one, in time, and made for
// the sandbox as it is now.
func lockCloudSave(ctx context.Context, tx pgx.Tx, s CloudSave) error {
	if err := tx.QueryRow(ctx, `SELECT id FROM threads WHERE id = $1 FOR UPDATE`, s.ThreadID).Scan(new(string)); errors.Is(err, pgx.ErrNoRows) {
		return ErrCloudSaveLate
	} else if err != nil {
		return err
	}
	if err := lockSavedSandbox(ctx, tx, s.SandboxID, s.ThreadID, s.Use, s.Op); err != nil {
		return err
	}
	var newest bool
	err := tx.QueryRow(ctx, `SELECT s.storing_until > clock_timestamp() AND s.number = n.last FROM cloud_saves s JOIN cloud_save_numbers n USING (thread_id)
		WHERE s.id = $1 AND s.state <> 'kept'`, s.ID).Scan(&newest)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if !newest {
		return ErrCloudSaveLate
	}
	return nil
}

// keepCloudSaveTx makes the staged save s the current one of its thread, in the transaction that writes the confirmed pause of
// its sandbox: both or neither. It returns the ids of the saves that it replaces; their files can go once this is committed. A
// complete save stays beside a newer one that isn't, so there are never more than two.
func keepCloudSaveTx(ctx context.Context, tx pgx.Tx, s CloudSave) (replaced []string, err error) {
	if err := lockCloudSave(ctx, tx, s); err != nil {
		return nil, err
	}
	var complete bool
	err = tx.QueryRow(ctx, `UPDATE cloud_saves SET state = 'kept', storing_until = NULL WHERE id = $1 AND state = 'staged' RETURNING complete`, s.ID).Scan(&complete)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrCloudSaveLate
	} else if err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `DELETE FROM cloud_saves WHERE thread_id = $1 AND number < $2 AND state = 'kept' AND ($3 OR id IS DISTINCT FROM
		(SELECT id FROM cloud_saves WHERE thread_id = $1 AND number < $2 AND state = 'kept' AND complete ORDER BY number DESC LIMIT 1)) RETURNING id`, s.ThreadID, s.Number, complete)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// PauseWithCloudSave writes the pause that the provider has confirmed, and makes the staged save s the current one with it. The
// sandbox is still the one that s was made for, under the same claim, or neither happens.
func (d *DB) PauseWithCloudSave(ctx context.Context, s CloudSave, patch CloudSandboxPatch, ev *CloudEventRow) (r CloudSandboxRow, replaced []string, err error) {
	patch.Op = &s.Op // the end of the claim
	err = pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if replaced, err = keepCloudSaveTx(ctx, tx, s); err != nil {
			return err
		}
		return d.transitionCloudSandboxTx(ctx, tx, s.SandboxID, -1, protocol.CloudSandboxPaused, patch, ev, nil)
	})
	if err != nil {
		return CloudSandboxRow{}, nil, fmt.Errorf("pause with cloud save: %w", err)
	}
	r, err = d.GetCloudSandbox(ctx, s.SandboxID)
	return r, replaced, err
}

// DropCloudSaveCopy forgets an attempt that has failed. dropped is false when it is a kept save after all, or staged: then only
// whoever settles the pause of its sandbox knows what it is worth. Without that it goes when its time is over.
func (d *DB) DropCloudSaveCopy(ctx context.Context, id string) (dropped bool, err error) {
	tag, err := d.pool.Exec(ctx, `DELETE FROM cloud_saves WHERE id = $1 AND state = 'storing'`, id)
	if err != nil {
		return false, fmt.Errorf("drop cloud save copy: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// CloudSaves are the checked saves of a thread, the newest first.
func (d *DB) CloudSaves(ctx context.Context, threadID string) ([]CloudSave, error) {
	rows, err := d.pool.Query(ctx, `SELECT `+cloudSaveCols+` FROM cloud_saves WHERE thread_id = $1 AND state = 'kept' ORDER BY number DESC`, threadID)
	if err != nil {
		return nil, fmt.Errorf("list cloud saves: %w", err)
	}
	return pgx.CollectRows(rows, scanCloudSave)
}

// CloudSaveKept is how long a save stays after its sandbox has ended (TH-74, 2026-12-24).
const CloudSaveKept = 30 * 24 * time.Hour

// CloudSaveIDs are all saves whose files have to stay. It first forgets attempts that nobody makes any more, and saves whose
// time is over. While its sandbox is there, a save has no date.
func (d *DB) CloudSaveIDs(ctx context.Context) (map[string]bool, error) {
	if _, err := d.pool.Exec(ctx, `DELETE FROM cloud_saves s WHERE (s.state <> 'kept' AND s.storing_until <= clock_timestamp())
		OR (s.state = 'kept' AND EXISTS (SELECT 1 FROM cloud_sandboxes b WHERE b.id = s.sandbox_id AND b.state IN ('killed', 'failed')
			AND GREATEST(b.ended_at, s.checked_at) <= clock_timestamp() - make_interval(secs => $1)))`, CloudSaveKept.Seconds()); err != nil {
		return nil, fmt.Errorf("forget old cloud saves: %w", err)
	}
	rows, err := d.pool.Query(ctx, `SELECT id FROM cloud_saves`)
	if err != nil {
		return nil, fmt.Errorf("list cloud saves: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	out := make(map[string]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}
	return out, err
}
