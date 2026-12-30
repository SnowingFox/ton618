package db

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// TeamProjectIDs returns the projects that a thread works with: its own, its captain's and those of the captain's crew, also of
// archived ones. For a captain that is its own and its crew's. A thread without a captain only has its own.
func (d *DB) TeamProjectIDs(ctx context.Context, threadID string) ([]string, error) {
	rows, err := d.pool.Query(ctx, `
		WITH me AS (SELECT id, workspace_id, CASE WHEN is_captain THEN id ELSE COALESCE(captain_id, integration_bot_id) END AS captain FROM threads WHERE id = $1)
		SELECT DISTINCT t.project_id FROM me JOIN threads t ON t.workspace_id = me.workspace_id AND (t.id = me.id OR t.id = me.captain OR t.captain_id = me.captain)
		WHERE t.project_id IS NOT NULL ORDER BY 1`, threadID)
	if err != nil {
		return nil, fmt.Errorf("list projects of a team: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("list projects of a team: %w", err)
	}
	return ids, nil
}
