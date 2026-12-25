package db

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// Moved names what a wake is about (TON-499).
type Moved struct {
	ThreadIDs, IssueIDs []string
	FlowID              string
	StepKeys            []string // "" = the flow itself: a person reopened it
}

// LastMover is the person who set off the latest change on any of it: whoever the last turn acted for, or a person
// who changed an issue or a step by hand. "" when nobody is known.
func (d *DB) LastMover(ctx context.Context, m Moved) (string, error) {
	var who string
	err := d.pool.QueryRow(ctx, `
		SELECT who FROM (
			SELECT COALESCE(NULLIF(t.caused_by, ''), t.user_id, th.created_by_user_id, '') AS who, t.started_at AS at
				FROM turns t JOIN threads th ON th.id = t.thread_id WHERE t.thread_id = ANY($1)
			UNION ALL SELECT actor_id, created_at FROM issue_events WHERE issue_id = ANY($2) AND actor_kind = 'user' AND actor_id <> ''
			UNION ALL SELECT actor_id, created_at FROM flow_events WHERE flow_id = $3 AND step_key = ANY($4) AND actor_kind = 'user' AND actor_id <> ''
				AND (step_key <> '' OR (kind = 'state_changed' AND to_value = 'active'))
		) moves ORDER BY at DESC LIMIT 1`, m.ThreadIDs, m.IssueIDs, m.FlowID, m.StepKeys).Scan(&who)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("read who moved it last: %w", err)
	}
	return who, nil
}
