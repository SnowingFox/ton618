package db

import (
	"context"
	"strconv"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// CloudShellOpenedBy is who opened the shell with this pid that still runs in a sandbox, by its events. ErrNotFound: no shell
// with it was opened, or that one has ended and the pid is another process now. A pause ends no shell.
func (d *DB) CloudShellOpenedBy(ctx context.Context, sandboxID string, pid uint32) (userID string, err error) {
	err = d.pool.QueryRow(ctx, `
		SELECT actor_id FROM (
			SELECT actor_id, type, data->>'reason' AS reason FROM cloud_sandbox_events
			WHERE sandbox_id = $1 AND type IN ($2, $3) AND data->>'pid' = $4
			ORDER BY at DESC, id DESC LIMIT 1
		) last WHERE type = $2 OR reason = 'paused'`,
		sandboxID, protocol.CloudEventShellOpened, protocol.CloudEventShellClosed, strconv.FormatUint(uint64(pid), 10)).Scan(&userID)
	return userID, mapNotFound(err)
}
