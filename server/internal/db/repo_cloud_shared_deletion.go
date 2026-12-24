package db

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// SharedWorkUnsavedError refuses a deletion (TON-430). Nobody gets at a shared disk any more once one of its threads is
// deleted, so all work on it has to be proven saved before that. Nothing was changed.
type SharedWorkUnsavedError struct {
	Disk    CloudDiskUse
	Threads []string // whose work is not proven saved
}

func (e *SharedWorkUnsavedError) Error() string {
	return fmt.Sprintf("the work of %d threads in a shared cloud sandbox is not saved", len(e.Threads))
}

// CloudSaveProof is the save that a deletion made itself, right before it (TON-430). No other save permits it, however new:
// the remote can have lost the branch since then.
type CloudSaveProof struct {
	SandboxID string
	Until     time.Time // CloudSandboxRow.SaveUntil after that save. Every later save has another one
}

// proofFor is the proof for one sandbox, nil when the deletion didn't save it.
func proofFor(proofs []CloudSaveProof, sandboxID string) *time.Time {
	for _, p := range proofs {
		if p.SandboxID == sandboxID {
			return &p.Until
		}
	}
	return nil
}

// cloudProvenBy: the save that ended at the time in parameter until proved everything on the disk of s saved, and nothing can
// have changed it since.
func cloudProvenBy(until string) string {
	return `(s.use_count = 0 OR (s.state = 'paused' AND s.save_outcome = 'saved' AND s.save_use = s.use_count
		AND COALESCE(s.save_until = ` + until + `::timestamptz, FALSE)
		AND NOT COALESCE(s.op_until > clock_timestamp(), FALSE) AND ` + cloudHolder + ` = ''))`
}

// unsavedSharedWorkTx looks at a locked sandbox: nil when it was never shared, or when the work of everybody who ever worked
// there is proven saved by this deletion, or when its end is decided.
func unsavedSharedWorkTx(ctx context.Context, tx pgx.Tx, sandboxID string, proofs []CloudSaveProof) (*SharedWorkUnsavedError, error) {
	found := &SharedWorkUnsavedError{Disk: CloudDiskUse{ID: sandboxID}}
	err := tx.QueryRow(ctx, `SELECT s.use_count, `+cloudSaveFailure+`, ARRAY(SELECT m.thread_id FROM cloud_sandbox_members m WHERE m.sandbox_id = s.id
			AND (m.left_at IS NULL OR m.saved_at IS NULL) AND s.state <> 'killing' AND NOT `+cloudProvenBy("$2")+` ORDER BY m.joined_at, m.thread_id)
		FROM cloud_sandboxes s WHERE s.id = $1`, sandboxID, proofFor(proofs, sandboxID)).Scan(&found.Disk.Use, &found.Disk.Failure, &found.Threads)
	if err != nil {
		return nil, fmt.Errorf("work in a shared sandbox: %w", err)
	}
	if len(found.Threads) == 0 {
		return nil, nil
	}
	return found, nil
}

// refuseUnsavedSharedWorkTx is for a deletion after which the work on shared disks can't be saved any more, because it takes
// away where the work belongs: a project, or the captain of a crew. Members of a disk are threads $1 matches in where.
func refuseUnsavedSharedWorkTx(ctx context.Context, tx pgx.Tx, where, id string, proofs []CloudSaveProof) error {
	// The threads first, like every other deletion and a thread that joins.
	if _, err := tx.Exec(ctx, `SELECT t.id FROM threads t WHERE `+where+` AND EXISTS (SELECT 1 FROM cloud_sandbox_members m WHERE m.thread_id = t.id) ORDER BY t.id FOR UPDATE`, id); err != nil {
		return fmt.Errorf("lock threads that share a sandbox: %w", err)
	}
	rows, err := tx.Query(ctx, `SELECT s.id FROM cloud_sandboxes s WHERE s.state NOT IN ('killed','failed') AND EXISTS (
			SELECT 1 FROM cloud_sandbox_members m JOIN threads t ON t.id = m.thread_id WHERE m.sandbox_id = s.id AND `+where+`)
		ORDER BY s.id FOR UPDATE OF s`, id)
	if err != nil {
		return fmt.Errorf("lock shared sandboxes: %w", err)
	}
	boxes, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return fmt.Errorf("lock shared sandboxes: %w", err)
	}
	for _, box := range boxes {
		if found, err := unsavedSharedWorkTx(ctx, tx, box, proofs); err != nil {
			return err
		} else if found != nil {
			return found
		}
	}
	return nil
}
