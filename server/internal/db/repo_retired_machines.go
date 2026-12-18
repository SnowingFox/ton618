package db

import (
	"context"
	"fmt"
)

// RetiredDockerMachine is a live docker machine row left from before TON-207.
type RetiredDockerMachine struct {
	ID         string
	PoolNodeID string
}

// ListRetiredDockerMachines returns docker machines that are not deleted (the docker provider is
// retired; the server reaps their containers and marks them deleted once).
func (d *DB) ListRetiredDockerMachines(ctx context.Context) ([]RetiredDockerMachine, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT id, pool_node_id FROM machines
		WHERE provider = 'docker' AND deleted_at IS NULL AND state <> 'deleted'`)
	if err != nil {
		return nil, fmt.Errorf("list docker machines: %w", err)
	}
	defer rows.Close()
	var out []RetiredDockerMachine
	for rows.Next() {
		var m RetiredDockerMachine
		if err := rows.Scan(&m.ID, &m.PoolNodeID); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
