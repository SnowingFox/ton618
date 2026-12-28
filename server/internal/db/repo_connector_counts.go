package db

import "context"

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
