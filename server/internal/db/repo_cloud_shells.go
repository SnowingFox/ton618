package db

import (
	"context"
	"strconv"
	"time"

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

// SeeCloudShellConnection says that the connection with this id is in a shell now.
func (d *DB) SeeCloudShellConnection(ctx context.Context, id, sandboxID string, pid uint32) error {
	_, err := d.pool.Exec(ctx, `INSERT INTO cloud_shell_connections (id, sandbox_id, pid) VALUES ($1, $2, $3)
		ON CONFLICT (id) DO UPDATE SET seen_at = now()`, id, sandboxID, int64(pid))
	return err
}

// LeaveCloudShellConnection says that the connection has ended. It also removes those of long ago.
func (d *DB) LeaveCloudShellConnection(ctx context.Context, id string) error {
	if _, err := d.pool.Exec(ctx, `UPDATE cloud_shell_connections SET left_at = now() WHERE id = $1`, id); err != nil {
		return err
	}
	_, err := d.pool.Exec(ctx, `DELETE FROM cloud_shell_connections WHERE seen_at < now() - interval '1 day'`)
	return err
}

// ClaimIdleCloudShell is asked by a server before it ends a shell that looks empty from there. inUse: somebody is in it on any
// server (seen within seen), or left it less than left ago. If not, exactly one server gets claimed.
func (d *DB) ClaimIdleCloudShell(ctx context.Context, sandboxID string, pid uint32, seen, left time.Duration) (inUse, claimed bool, err error) {
	err = d.pool.QueryRow(ctx, `
		WITH used AS (SELECT EXISTS (SELECT 1 FROM cloud_shell_connections WHERE sandbox_id = $1 AND pid = $2 AND
			CASE WHEN left_at IS NULL THEN seen_at > now() - make_interval(secs => $3) ELSE left_at > now() - make_interval(secs => $4) END) AS yes),
		mine AS (DELETE FROM cloud_shell_connections WHERE sandbox_id = $1 AND pid = $2 AND NOT (SELECT yes FROM used) RETURNING 1)
		SELECT (SELECT yes FROM used), EXISTS (SELECT 1 FROM mine)`,
		sandboxID, int64(pid), seen.Seconds(), left.Seconds()).Scan(&inUse, &claimed)
	return inUse, claimed, err
}
