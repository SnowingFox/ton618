package db

import "context"

type ComputerSubscription struct {
	NodeID, Provider, OpenCodeAccountID string
	Models                              []string
}

func (d *DB) ComputerSubscriptions(ctx context.Context, ws, user, nodeID string) ([]ComputerSubscription, error) {
	rows, err := d.pool.Query(ctx, `SELECT c.node_id,c.provider,c.models,c.opencode_account_id
 FROM computer_subscriptions c JOIN nodes n ON n.id=c.node_id
 WHERE c.workspace_id=$1 AND c.user_id=$2 AND ($3='' OR c.node_id=$3)
 AND n.workspace_id=c.workspace_id AND n.owner_user_id=c.user_id
 AND n.revoked_at IS NULL AND n.access='personal' AND NOT n.selected_members AND n.kind IN ('device','embedded')
 ORDER BY c.node_id,c.provider`, ws, user, nodeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var all []ComputerSubscription
	for rows.Next() {
		var c ComputerSubscription
		if err := rows.Scan(&c.NodeID, &c.Provider, &c.Models, &c.OpenCodeAccountID); err != nil {
			return nil, err
		}
		all = append(all, c)
	}
	return all, rows.Err()
}

func (d *DB) ConnectComputer(ctx context.Context, ws, user string, c ComputerSubscription) error {
	if c.Models == nil {
		c.Models = []string{}
	}
	res, err := d.pool.Exec(ctx, `INSERT INTO computer_subscriptions(workspace_id,user_id,node_id,provider,models,opencode_account_id)
 SELECT $1,$2,$3,$4,$5,$6 FROM nodes WHERE workspace_id=$1 AND owner_user_id=$2 AND id=$3 AND revoked_at IS NULL
 AND access='personal' AND NOT selected_members AND kind IN ('device','embedded')
 ON CONFLICT(workspace_id,user_id,node_id,provider) DO UPDATE SET models=EXCLUDED.models, opencode_account_id=EXCLUDED.opencode_account_id`, ws, user, c.NodeID, c.Provider, c.Models, c.OpenCodeAccountID)
	if err == nil && res.RowsAffected() != 1 {
		return ErrNotFound
	}
	return err
}

func (d *DB) DisconnectComputer(ctx context.Context, ws, user, nodeID, provider string) error {
	_, err := d.pool.Exec(ctx, `DELETE FROM computer_subscriptions WHERE workspace_id=$1 AND user_id=$2 AND node_id=$3 AND provider=$4`, ws, user, nodeID, provider)
	return err
}
