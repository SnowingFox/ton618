package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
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

// FinishIssueAnswerSubmission stores the owner's results for every other copy.
func (d *DB) FinishIssueAnswerSubmission(ctx context.Context, key string, results []byte) error {
	if _, err := d.pool.Exec(ctx, `UPDATE issue_answer_submissions SET results = $2 WHERE key = $1`, key, results); err != nil {
		return fmt.Errorf("finish issue answer submission: %w", err)
	}
	return nil
}
