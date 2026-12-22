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

const issueAnswerSubmissionKeep = 24 * time.Hour

// ClaimIssueAnswerSubmission makes the caller the owner of a submission, or returns the owner's
// results: nil while it still works. A submission whose owner left no results within lease has a new
// owner. Finished ones are kept for a day.
func (d *DB) ClaimIssueAnswerSubmission(ctx context.Context, key string, now time.Time, lease time.Duration) (owner bool, results []byte, err error) {
	tag, err := d.pool.Exec(ctx, `
		INSERT INTO issue_answer_submissions AS s (key, claimed_at) VALUES ($1, $2)
		ON CONFLICT (key) DO UPDATE SET claimed_at = EXCLUDED.claimed_at
		WHERE s.results IS NULL AND s.claimed_at < $3
	`, key, now, now.Add(-lease))
	if err != nil {
		return false, nil, fmt.Errorf("claim issue answer submission: %w", err)
	}
	if tag.RowsAffected() == 1 {
		if _, err := d.pool.Exec(ctx, `DELETE FROM issue_answer_submissions WHERE claimed_at < $1`, now.Add(-issueAnswerSubmissionKeep)); err != nil {
			return false, nil, fmt.Errorf("drop old issue answer submissions: %w", err)
		}
		return true, nil, nil
	}
	err = d.pool.QueryRow(ctx, `SELECT results FROM issue_answer_submissions WHERE key = $1`, key).Scan(&results)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return false, nil, fmt.Errorf("read issue answer submission: %w", err)
	}
	return false, results, nil
}

// addSubmissionAskTx notes a question that submission key closes, in the transaction that closes it.
func addSubmissionAskTx(ctx context.Context, tx pgx.Tx, key string, ask protocol.IssueAsk) error {
	raw, err := json.Marshal([]protocol.IssueAsk{ask})
	if err != nil {
		return fmt.Errorf("marshal submitted issue ask: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE issue_answer_submissions SET answered = answered || $2::jsonb WHERE key = $1`, key, raw); err != nil {
		return fmt.Errorf("note submitted issue ask: %w", err)
	}
	return nil
}

// FinishIssueAnswerSubmission turns a submission from open to done, once: it stores the results for
// every other copy and hands the caller every question the submission closed, also under an earlier
// owner that went away. Only who gets them may wake the askers. For a submission that is already done
// there are none.
func (d *DB) FinishIssueAnswerSubmission(ctx context.Context, key string, results []byte) ([]protocol.IssueAsk, error) {
	var raw []byte
	err := d.pool.QueryRow(ctx, `
		WITH before AS (SELECT answered FROM issue_answer_submissions WHERE key = $1 AND results IS NULL FOR UPDATE)
		UPDATE issue_answer_submissions s SET results = $2, answered = '[]'
		FROM before WHERE s.key = $1
		RETURNING before.answered
	`, key, results).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("finish issue answer submission: %w", err)
	}
	var asks []protocol.IssueAsk
	if err := json.Unmarshal(raw, &asks); err != nil {
		return nil, fmt.Errorf("read submitted issue asks: %w", err)
	}
	return asks, nil
}
