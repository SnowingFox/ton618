package db

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// WaitingNote is a note that nobody has read yet, as its reader sees it.
type WaitingNote struct {
	NoteFacts
	Shown protocol.WaitsForOwner
}

// WaitingNotes lists what a turn of the thread that acts for userID could read, oldest first. What starts a turn of its own
// soon is not in it.
func (d *DB) WaitingNotes(ctx context.Context, threadID, userID string) ([]WaitingNote, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT n.caused_by, n.caused_via, n.caused_directly, COALESCE(n.source->>'serverText', ''), COALESCE(n.source->>'noOthers', '') = 'true', `+forOwnerNote+`,
			n.id, COALESCE(n.source->>'kind', ''), COALESCE(NULLIF(n.source->'items'->0->>'threadCode', ''), n.source->>'threadCode', ''),
			COALESCE(n.source->'items'->0->>'status', ''), CASE WHEN u.id = $2 THEN '' ELSE COALESCE(u.name, '') END
		FROM thread_notes n
		LEFT JOIN turns t ON t.id = COALESCE(NULLIF(n.source->'items'->0->>'updateId', ''), NULLIF(n.source->'items'->0->>'turnId', ''), n.source->>'turnId')
		LEFT JOIN users u ON u.id = COALESCE(NULLIF(t.caused_by, ''), t.user_id)
		WHERE n.thread_id = $1 AND n.due_at IS NULL AND (n.user_id = '' OR $2 = '' OR n.user_id = $2) AND `+freeNote+` ORDER BY n.seq`, threadID, strings.TrimSpace(userID))
	if err != nil {
		return nil, fmt.Errorf("list what waits: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (n WaitingNote, err error) {
		err = row.Scan(&n.Cause.By, &n.Cause.Via, &n.Cause.Directly, &n.ServerText, &n.NoOthers, &n.ForOwner,
			&n.Shown.ID, &n.Shown.Kind, &n.Shown.ThreadCode, &n.Shown.Status, &n.Shown.PersonName)
		return n, err
	})
	if err != nil {
		return nil, fmt.Errorf("list what waits: %w", err)
	}
	return out, nil
}
