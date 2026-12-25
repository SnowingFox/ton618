package db

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// WaitsForOwner lists what another person set off and the thread's owner has not read yet, oldest first (TON-499).
func (d *DB) WaitsForOwner(ctx context.Context, threadID string) ([]protocol.WaitsForOwner, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT n.id, COALESCE(n.source->>'kind', ''), COALESCE(NULLIF(n.source->'items'->0->>'threadCode', ''), n.source->>'threadCode', ''),
			COALESCE(n.source->'items'->0->>'status', ''), COALESCE(u.name, '')
		FROM thread_notes n
		LEFT JOIN turns t ON t.id = COALESCE(NULLIF(n.source->'items'->0->>'updateId', ''), NULLIF(n.source->'items'->0->>'turnId', ''), n.source->>'turnId')
		LEFT JOIN users u ON u.id = COALESCE(NULLIF(t.caused_by, ''), t.user_id)
		WHERE n.thread_id = $1 AND `+forOwnerNote+` AND `+freeNote+` ORDER BY n.seq`, threadID)
	if err != nil {
		return nil, fmt.Errorf("list what waits for the owner: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[protocol.WaitsForOwner])
	if err != nil {
		return nil, fmt.Errorf("list what waits for the owner: %w", err)
	}
	return out, nil
}
