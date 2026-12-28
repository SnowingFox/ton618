package db

import (
	"context"
	"fmt"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// CountExternalConversationsByConnector returns the number of external conversations per connector
// in workspaceID in a single batch query so GET /api/connectors avoids N+1 queries.
func (d *DB) CountExternalConversationsByConnector(ctx context.Context, workspaceID string) (map[string]int, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	rows, err := d.pool.Query(ctx, `
		SELECT e.connector_id, COUNT(*)
		FROM external_conversations e
		JOIN connectors c ON c.id = e.connector_id
		WHERE c.workspace_id = $1
		GROUP BY e.connector_id
	`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]int)
	for rows.Next() {
		var connectorID string
		var count int
		if err := rows.Scan(&connectorID, &count); err != nil {
			return nil, err
		}
		out[connectorID] = count
	}
	return out, rows.Err()
}

// ListConnectorAgents returns all non-archived managed connector agents (`captain_kind = 'connector'`)
// visible to viewerUserID in workspaceID, using the partial index directly so ordinary threads never
// push older managed agents past a row limit.
func (d *DB) ListConnectorAgents(ctx context.Context, workspaceID, viewerUserID string) ([]protocol.Thread, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	rows, err := d.pool.Query(ctx, `
		SELECT `+threadSelectCols+`
		FROM threads
		WHERE workspace_id = $1
			AND is_captain = TRUE
			AND captain_kind = 'connector'
			AND archived = FALSE
			AND parent_thread_id IS NULL
			AND (visibility = 'workspace' OR (created_by_user_id IS NOT NULL AND $2 <> '' AND (created_by_user_id = $2 OR $2 = ANY(editor_user_ids))))
		ORDER BY pinned DESC, last_activity_at DESC
	`, workspaceID, viewerUserID)
	if err != nil {
		return nil, fmt.Errorf("list connector agents: %w", err)
	}
	defer rows.Close()
	out := make([]protocol.Thread, 0)
	for rows.Next() {
		t, err := scanThread(rows)
		if err != nil {
			return nil, fmt.Errorf("scan connector agent: %w", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// CaptainCrewSummary aggregates crew counts for one captain from ListCrewThreadsByCaptains.
type CaptainCrewSummary struct {
	ID       string
	Captain  string
	Status   protocol.ThreadStatus
}

// ListCrewThreadsByCaptains returns non-archived crew threads belonging to any captain in captainIDs
// that viewerUserID may see, without applying an unrelated global thread cap.
func (d *DB) ListCrewThreadsByCaptains(ctx context.Context, workspaceID, viewerUserID string, captainIDs []string) ([]CaptainCrewSummary, error) {
	if len(captainIDs) == 0 {
		return nil, nil
	}
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	rows, err := d.pool.Query(ctx, `
		SELECT id, captain_id, status
		FROM threads
		WHERE workspace_id = $1
			AND captain_id = ANY($2)
			AND archived = FALSE
			AND parent_thread_id IS NULL
			AND (visibility = 'workspace' OR (created_by_user_id IS NOT NULL AND $3 <> '' AND (created_by_user_id = $3 OR $3 = ANY(editor_user_ids))))
	`, workspaceID, captainIDs, viewerUserID)
	if err != nil {
		return nil, fmt.Errorf("list crew threads by captains: %w", err)
	}
	defer rows.Close()
	var out []CaptainCrewSummary
	for rows.Next() {
		var row CaptainCrewSummary
		var status string
		if err := rows.Scan(&row.ID, &row.Captain, &status); err != nil {
			return nil, fmt.Errorf("scan crew summary: %w", err)
		}
		row.Status = protocol.ThreadStatus(status)
		out = append(out, row)
	}
	return out, rows.Err()
}
