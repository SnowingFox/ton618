package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// CrewBatchMember is one crew thread of a batch and how it stands: working, finished, failed,
// archived, released or deleted.
type CrewBatchMember struct {
	ThreadID, Code, Title, State string
}

// CrewBatchWake is the "all finished" wake of a batch nobody summarised (migration 095).
type CrewBatchWake struct {
	BatchID   string
	CaptainID string
	Members   []CrewBatchMember
}

// crewBatchClaimLease is how long a claimed wake may stay undelivered before another server takes it.
const crewBatchClaimLease = 2 * time.Minute

// NoteCrewReport records that a finished-work or failure report of the captain's current batch is on
// its way to the captain, and returns the batch it belongs to ("" when no crew works). The captain's
// answer to that report is the batch's summary.
func (d *DB) NoteCrewReport(ctx context.Context, captainID string) (string, error) {
	var id string
	err := d.withCrewBatchLock(ctx, captainID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			UPDATE crew_batches SET reported_at = COALESCE(reported_at, NOW())
			WHERE captain_id = $1 AND finished_at IS NULL RETURNING id
		`, captainID).Scan(&id)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// SummarizeCrewBatches records turnID as the summary of the captain's given batches. A batch keeps
// its first summary, and a due wake is dropped.
func (d *DB) SummarizeCrewBatches(ctx context.Context, captainID, turnID string, batchIDs []string) error {
	if len(batchIDs) == 0 {
		return nil
	}
	return d.withCrewBatchLock(ctx, captainID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			UPDATE crew_batches
			SET summary_turn_id = $3, summarized_at = NOW(), wake_due_at = CASE WHEN wake_sent_at IS NULL THEN NULL ELSE wake_due_at END
			WHERE captain_id = $1 AND id = ANY($2) AND summarized_at IS NULL
		`, captainID, batchIDs, turnID)
		return err
	})
}

// CaptainsOwedCrewWake lists the captains with a batch whose wake is due and not delivered.
func (d *DB) CaptainsOwedCrewWake(ctx context.Context) ([]string, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT DISTINCT captain_id FROM crew_batches
		WHERE wake_due_at IS NOT NULL AND wake_sent_at IS NULL
			AND (wake_claimed_at IS NULL OR wake_claimed_at < NOW() - make_interval(secs => $1))
	`, crewBatchClaimLease.Seconds())
	if err != nil {
		return nil, fmt.Errorf("captains owed a crew wake: %w", err)
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// ClaimCrewBatchWake takes the captain's oldest due wake for delivery. Exactly one caller gets it,
// until ReleaseCrewBatchWake gives it back or the claim runs out.
func (d *DB) ClaimCrewBatchWake(ctx context.Context, captainID string) (CrewBatchWake, bool, error) {
	out := CrewBatchWake{CaptainID: captainID}
	err := d.withCrewBatchLock(ctx, captainID, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `
			UPDATE crew_batches SET wake_claimed_at = NOW()
			WHERE id = (
				SELECT id FROM crew_batches
				WHERE captain_id = $1 AND wake_due_at IS NOT NULL AND wake_sent_at IS NULL AND summarized_at IS NULL
					AND (wake_claimed_at IS NULL OR wake_claimed_at < NOW() - make_interval(secs => $2))
				ORDER BY opened_at LIMIT 1
			) RETURNING id
		`, captainID, crewBatchClaimLease.Seconds()).Scan(&out.BatchID); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `
			SELECT m.thread_id, COALESCE(NULLIF(t.code, ''), m.thread_code), COALESCE(NULLIF(t.title, ''), m.title), m.state
			FROM crew_batch_members m LEFT JOIN threads t ON t.id = m.thread_id
			WHERE m.batch_id = $1 ORDER BY m.changed_at, m.thread_id
		`, out.BatchID)
		if err != nil {
			return err
		}
		out.Members, err = pgx.CollectRows(rows, pgx.RowToStructByPos[CrewBatchMember])
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return CrewBatchWake{}, false, nil
	}
	if err != nil {
		return CrewBatchWake{}, false, fmt.Errorf("claim crew batch wake: %w", err)
	}
	return out, true, nil
}

// ConfirmCrewBatchWake marks a claimed wake as delivered: it never goes out again.
func (d *DB) ConfirmCrewBatchWake(ctx context.Context, batchID string) error {
	_, err := d.pool.Exec(ctx, `UPDATE crew_batches SET wake_sent_at = NOW() WHERE id = $1 AND wake_sent_at IS NULL`, batchID)
	return err
}

// ReleaseCrewBatchWake gives an undelivered wake back, to be tried again.
func (d *DB) ReleaseCrewBatchWake(ctx context.Context, batchID string) error {
	_, err := d.pool.Exec(ctx, `UPDATE crew_batches SET wake_claimed_at = NULL WHERE id = $1 AND wake_sent_at IS NULL`, batchID)
	return err
}

func (d *DB) withCrewBatchLock(ctx context.Context, captainID string, fn func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT ton618_lock_crew_batch($1)`, captainID); err != nil {
			return err
		}
		return fn(tx)
	})
}
