package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// CloudSave is one stored copy of a sandbox's disk (migration 123). Only a kept one was read back and checked, and its sandbox
// was paused right after it.
type CloudSave struct {
	ID, WorkspaceID, SandboxID string
	Threads                    []string // whose work is in it: everybody who ever worked on the disk
	Use, Op, Number            int64
	Kept                       bool
	Bytes                      int64
	SHA256                     string
	Complete                   bool
	Digest                     string // of the list of the work in it ("" = not known)
	Unchanged                  bool   // from Stage: this kept save still has everything, so there is no new one
	Report                     CloudSaveReport
	CreatedAt                  time.Time
	CheckedAt                  *time.Time
	KeptUntil                  *time.Time // nil while its sandbox is there
}

// CloudSaveReport names what a save doesn't have.
type CloudSaveReport struct {
	NotSaved  []string `json:"notSaved,omitempty"`
	Emptied   []string `json:"emptied,omitempty"` // secret files without their content in commits that are all there
	Doubts    []string `json:"doubts,omitempty"`
	Installed []string `json:"installed,omitempty"`
}

var (
	// ErrCloudSavesFull: with this save all of them would take more room than they may.
	ErrCloudSavesFull = errors.New("there is no room for another save")
	// ErrCloudSaveLate: the sandbox was used, woken or replaced since this attempt began, a newer attempt has begun, somebody
	// new works on the disk, or its time is over. Its result counts for nothing.
	ErrCloudSaveLate = errors.New("the sandbox has changed since this save began")
	// ErrCloudSaveNobodys: a thread that worked on this disk was deleted. Nobody can show any more that they may read its work,
	// so a copy would help nobody.
	ErrCloudSaveNobodys = errors.New("the sandbox has the work of a deleted thread")
)

// lockCloudSaves lets one transaction at a time count the room that all saves take.
const lockCloudSaves = `SELECT pg_advisory_xact_lock(618000362)`

// CloudSaveKept is how long a save stays after its sandbox has ended (TH-74, 2026-12-24).
const CloudSaveKept = 30 * 24 * time.Hour

const cloudSaveCols = `c.id, c.workspace_id, c.sandbox_id, c.use_count, c.op_seq, c.number, c.state = 'kept', c.bytes, c.sha256, c.complete, c.digest, c.report, c.created_at, c.checked_at,
	ARRAY(SELECT t.thread_id FROM cloud_save_threads t WHERE t.save_id = c.id ORDER BY t.thread_id),
	(SELECT GREATEST(b.ended_at, c.checked_at) FROM cloud_sandboxes b WHERE b.id = c.sandbox_id AND b.state IN ('killed', 'failed'))`

func scanCloudSave(row pgx.CollectableRow) (s CloudSave, err error) {
	var report []byte
	var ended *time.Time
	if err = row.Scan(&s.ID, &s.WorkspaceID, &s.SandboxID, &s.Use, &s.Op, &s.Number, &s.Kept, &s.Bytes, &s.SHA256, &s.Complete, &s.Digest, &report, &s.CreatedAt, &s.CheckedAt, &s.Threads, &ended); err != nil {
		return s, err
	}
	if ended != nil {
		until := ended.Add(CloudSaveKept)
		s.KeptUntil = &until
	}
	return s, json.Unmarshal(report, &s.Report)
}

// threadsOfDisk are all that ever worked on the disk of a sandbox, by id, also those that were deleted since.
func threadsOfDisk(ctx context.Context, tx pgx.Tx, sandboxID string) (ids []string, err error) {
	err = tx.QueryRow(ctx, `SELECT ARRAY(SELECT m.thread_id FROM cloud_sandbox_members m WHERE m.sandbox_id = s.id UNION SELECT s.thread_id WHERE s.thread_id <> '' ORDER BY 1)
		FROM cloud_sandboxes s WHERE s.id = $1`, sandboxID).Scan(&ids)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrCloudSaveLate
	}
	return ids, err
}

// lockThreads holds on to threads, so that none of them is deleted meanwhile. all is false when one was deleted before. Always before a sandbox, like a deletion.
func lockThreads(ctx context.Context, tx pgx.Tx, ids []string) (all bool, err error) {
	rows, err := tx.Query(ctx, `SELECT id FROM threads WHERE id = ANY($1) ORDER BY id FOR KEY SHARE`, ids)
	if err != nil {
		return false, err
	}
	found, err := pgx.CollectRows(rows, pgx.RowTo[string])
	return len(found) == len(ids), err
}

// BeginCloudSaveCopy gives an attempt its number and reserves room for it: as many bytes as a save may have, before the first
// one is written. r is the sandbox as the caller holds it: its use and its operation claim have to be the current ones. all
// is how much every save together may take. It notes whose work the copy will have.
func (d *DB) BeginCloudSaveCopy(ctx context.Context, id string, r CloudSandboxRow, bytes, all int64, takes time.Duration) (CloudSave, error) {
	var out CloudSave
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		threads, err := threadsOfDisk(ctx, tx, r.ID)
		if err != nil {
			return err
		}
		if there, err := lockThreads(ctx, tx, threads); err != nil {
			return err
		} else if !there || len(threads) == 0 {
			return ErrCloudSaveNobodys
		}
		if err := lockSavedSandbox(ctx, tx, r.ID, threads, r.UseCount, r.OpSeq); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, lockCloudSaves); err != nil {
			return err
		}
		var taken int64
		if err := tx.QueryRow(ctx, cloudSavesTaken).Scan(&taken); err != nil {
			return err
		}
		if taken+bytes > all {
			return ErrCloudSavesFull
		}
		if _, err := tx.Exec(ctx, `WITH n AS (UPDATE cloud_sandboxes SET copy_number = copy_number + 1 WHERE id = $2 RETURNING copy_number, workspace_id, owner_user_id)
			INSERT INTO cloud_saves (id, workspace_id, owner_user_id, sandbox_id, use_count, op_seq, number, bytes, storing_until)
			SELECT $1, n.workspace_id, (SELECT u.id FROM users u WHERE u.id = n.owner_user_id), $2, $3, $4, n.copy_number, $5, clock_timestamp() + make_interval(secs => $6) FROM n`,
			id, r.ID, r.UseCount, r.OpSeq, bytes, takes.Seconds()); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO cloud_save_threads (save_id, thread_id, project_id) SELECT $1, t.id, t.project_id FROM threads t WHERE t.id = ANY($2)`, id, threads); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT `+cloudSaveCols+` FROM cloud_saves c WHERE c.id = $1`, id)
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

// lockSavedSandbox locks a sandbox and fails unless it still has this use and this claim, and nobody but threads ever worked on
// its disk. A spare one was replaced: what is on it is older than the work of the sandbox that took its place.
func lockSavedSandbox(ctx context.Context, tx pgx.Tx, id string, threads []string, use, op int64) error {
	// The lock first: a time that is read while this waits for it is an old one.
	if err := tx.QueryRow(ctx, `SELECT id FROM cloud_sandboxes WHERE id = $1 FOR UPDATE`, id).Scan(new(string)); errors.Is(err, pgx.ErrNoRows) {
		return ErrCloudSaveLate
	} else if err != nil {
		return err
	}
	var same bool
	err := tx.QueryRow(ctx, `SELECT NOT spare AND use_count = $2 AND op_seq = $3 AND COALESCE(op_until > clock_timestamp(), FALSE) AND state NOT IN ('killing', 'killed', 'failed')
		FROM cloud_sandboxes WHERE id = $1`, id, use, op).Scan(&same)
	if err != nil {
		return err
	}
	now, err := threadsOfDisk(ctx, tx, id)
	if err == nil && (!same || !slices.Equal(now, threads)) {
		err = ErrCloudSaveLate
	}
	return err
}

// StageCloudSave notes that the file of s was read back and checked. It is no copy that counts yet: its sandbox still runs, and
// what the disk had before stays. It keeps its room and its deadline.
func (d *DB) StageCloudSave(ctx context.Context, s CloudSave) error {
	report, err := json.Marshal(s.Report)
	if err != nil {
		return err
	}
	err = pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if err := lockCloudSave(ctx, tx, s); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE cloud_saves SET state = 'staged', bytes = $2, sha256 = $3, complete = $4, report = $5, digest = $6, checked_at = clock_timestamp()
			WHERE id = $1 AND state = 'storing' AND $2 <= bytes`, s.ID, s.Bytes, s.SHA256, s.Complete, report, s.Digest)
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

// lockCloudSave locks the threads, the sandbox and the attempt s, and fails unless s is the newest one, in time, and made for
// the sandbox as it is now.
func lockCloudSave(ctx context.Context, tx pgx.Tx, s CloudSave) error {
	if there, err := lockThreads(ctx, tx, s.Threads); err != nil {
		return err
	} else if !there {
		return ErrCloudSaveNobodys
	}
	if err := lockSavedSandbox(ctx, tx, s.SandboxID, s.Threads, s.Use, s.Op); err != nil {
		return err
	}
	var newest bool
	err := tx.QueryRow(ctx, `SELECT c.storing_until > clock_timestamp() AND c.number = b.copy_number FROM cloud_saves c JOIN cloud_sandboxes b ON b.id = c.sandbox_id
		WHERE c.id = $1 AND c.state <> 'kept'`, s.ID).Scan(&newest)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if !newest {
		return ErrCloudSaveLate
	}
	return nil
}

// keepCloudSaveTx makes the staged save s the current one of its disk, in the transaction that writes the confirmed pause of
// its sandbox: both or neither. It returns the ids of the saves that it replaces; their files can go once this is committed. A
// complete save stays beside a newer one that isn't, so a disk never has more than two. The saves of another disk stay: until
// a new sandbox can take them over (step 3), nothing says that their work is anywhere else.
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
	rows, err := tx.Query(ctx, `DELETE FROM cloud_saves WHERE sandbox_id = $1 AND number < $2 AND state = 'kept' AND ($3 OR id IS DISTINCT FROM
		(SELECT id FROM cloud_saves WHERE sandbox_id = $1 AND number < $2 AND state = 'kept' AND complete ORDER BY number DESC LIMIT 1)) RETURNING id`, s.SandboxID, s.Number, complete)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// stillCloudSaveTx notes that the kept save s has the work of the disk as it is now, under the claim s.Op.
func stillCloudSaveTx(ctx context.Context, tx pgx.Tx, s CloudSave) error {
	if there, err := lockThreads(ctx, tx, s.Threads); err != nil {
		return err
	} else if !there {
		return ErrCloudSaveNobodys
	}
	if err := lockSavedSandbox(ctx, tx, s.SandboxID, s.Threads, s.Use, s.Op); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `UPDATE cloud_saves c SET use_count = $2, op_seq = $3, checked_at = clock_timestamp() WHERE id = $1 AND state = 'kept'
		AND NOT EXISTS (SELECT 1 FROM cloud_saves n WHERE n.sandbox_id = c.sandbox_id AND n.number > c.number AND n.state <> 'storing')`, s.ID, s.Use, s.Op)
	if err == nil && tag.RowsAffected() == 0 {
		err = ErrCloudSaveLate
	}
	return err
}

// PauseWithCloudSave writes the pause that the provider has confirmed, and makes the staged save s the current one with it. The
// sandbox is still the one that s was made for, under the same claim, or neither happens.
func (d *DB) PauseWithCloudSave(ctx context.Context, s CloudSave, patch CloudSandboxPatch, ev *CloudEventRow) (r CloudSandboxRow, replaced []string, err error) {
	patch.Op = &s.Op // the end of the claim
	err = pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if s.Unchanged {
			err = stillCloudSaveTx(ctx, tx, s)
		} else {
			replaced, err = keepCloudSaveTx(ctx, tx, s)
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE cloud_sandboxes SET copy_fails = 0, copy_next = NULL WHERE id = $1`, s.SandboxID); err != nil {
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

// DropCloudSaveCopy forgets an attempt that has failed. gone: there is no such row any more, also because a thread in it was
// deleted, so its file can go. Not when it is a kept save after all, or staged: then only whoever settles the pause of its
// sandbox knows what it is worth. Without that it goes when its time is over.
func (d *DB) DropCloudSaveCopy(ctx context.Context, id string) (gone bool, err error) {
	if _, err := d.pool.Exec(ctx, `DELETE FROM cloud_saves WHERE id = $1 AND state = 'storing'`, id); err != nil {
		return false, fmt.Errorf("drop cloud save copy: %w", err)
	}
	if err := d.pool.QueryRow(ctx, `SELECT NOT EXISTS (SELECT 1 FROM cloud_saves WHERE id = $1)`, id).Scan(&gone); err != nil {
		return false, fmt.Errorf("drop cloud save copy: %w", err)
	}
	return gone, nil
}

// KeptCloudSaves are the ids of all saves that count.
func (d *DB) KeptCloudSaves(ctx context.Context) ([]string, error) {
	rows, err := d.pool.Query(ctx, `SELECT id FROM cloud_saves WHERE state = 'kept'`)
	if err != nil {
		return nil, fmt.Errorf("list kept cloud saves: %w", err)
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// ForgetCloudSaves forgets saves whose files are lost.
func (d *DB) ForgetCloudSaves(ctx context.Context, ids []string) error {
	if _, err := d.pool.Exec(ctx, `DELETE FROM cloud_saves WHERE id = ANY($1)`, ids); err != nil {
		return fmt.Errorf("forget lost cloud saves: %w", err)
	}
	return nil
}

// CloudSavesTaken is the room that all saves take now, with those under way at their full size.
func (d *DB) CloudSavesTaken(ctx context.Context) (bytes int64, err error) {
	if err = d.pool.QueryRow(ctx, cloudSavesTaken).Scan(&bytes); err != nil {
		return 0, fmt.Errorf("room of the cloud saves: %w", err)
	}
	return bytes, nil
}

const cloudSavesTaken = `SELECT COALESCE(SUM(bytes), 0)::bigint FROM cloud_saves WHERE state = 'kept' OR storing_until > clock_timestamp()`

// CloudSaves are the checked saves of a disk, the newest first.
func (d *DB) CloudSaves(ctx context.Context, sandboxID string) ([]CloudSave, error) {
	rows, err := d.pool.Query(ctx, `SELECT `+cloudSaveCols+` FROM cloud_saves c WHERE c.sandbox_id = $1 AND c.state = 'kept' ORDER BY c.number DESC`, sandboxID)
	if err != nil {
		return nil, fmt.Errorf("list cloud saves: %w", err)
	}
	return pgx.CollectRows(rows, scanCloudSave)
}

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

// CloudCopyUntil is until when a copy stays whose sandbox has ended.
func CloudCopyUntil(ended, checked time.Time) time.Time {
	if checked.After(ended) {
		ended = checked
	}
	return ended.Add(CloudSaveKept)
}
