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

// EnterCloudShell says that the connection with this id is in a shell now.
func (d *DB) EnterCloudShell(ctx context.Context, id, sandboxID string, pid uint32) error {
	_, err := d.pool.Exec(ctx, `INSERT INTO cloud_shell_connections (id, sandbox_id, pid) VALUES ($1, $2, $3) ON CONFLICT (id) DO NOTHING`,
		id, sandboxID, int64(pid))
	return err
}

// SeeCloudShellConnection says that the connection is still there. It doesn't come back after its shell was ended.
func (d *DB) SeeCloudShellConnection(ctx context.Context, id string) error {
	_, err := d.pool.Exec(ctx, `UPDATE cloud_shell_connections SET seen_at = now() WHERE id = $1`, id)
	return err
}

// LeaveCloudShell says that the connection has ended. It also removes those of long ago.
func (d *DB) LeaveCloudShell(ctx context.Context, id string) error {
	if _, err := d.pool.Exec(ctx, `UPDATE cloud_shell_connections SET left_at = now() WHERE id = $1`, id); err != nil {
		return err
	}
	_, err := d.pool.Exec(ctx, `DELETE FROM cloud_shell_connections WHERE seen_at < now() - interval '1 day'`)
	return err
}

// EndCloudShell takes the connections of a shell that has ended. Of several servers that saw it end, one is the first.
func (d *DB) EndCloudShell(ctx context.Context, sandboxID string, pid uint32) (first bool, err error) {
	tag, err := d.pool.Exec(ctx, `DELETE FROM cloud_shell_connections WHERE sandbox_id = $1 AND pid = $2`, sandboxID, int64(pid))
	return tag.RowsAffected() > 0, err
}

// ClaimIdleCloudShell is asked by a server before it ends a shell that looks empty from there. inUse: somebody is in it on any
// server, seen within seen. wait > 0: the last one left less than grace ago, and has that long to come back. If neither, exactly
// one server gets claimed, and the shell is its to end.
func (d *DB) ClaimIdleCloudShell(ctx context.Context, sandboxID string, pid uint32, seen, grace time.Duration) (inUse bool, wait time.Duration, claimed bool, err error) {
	var secs float64
	err = d.pool.QueryRow(ctx, `
		WITH now_in AS (SELECT
			COALESCE(bool_or(left_at IS NULL AND seen_at > now() - make_interval(secs => $3)), FALSE) AS used,
			GREATEST(COALESCE(EXTRACT(EPOCH FROM max(left_at) + make_interval(secs => $4) - now()), 0), 0)::float8 AS wait
			FROM cloud_shell_connections WHERE sandbox_id = $1 AND pid = $2),
		mine AS (DELETE FROM cloud_shell_connections
			WHERE sandbox_id = $1 AND pid = $2 AND (SELECT NOT used AND wait = 0 FROM now_in) RETURNING 1)
		SELECT used, wait, EXISTS (SELECT 1 FROM mine) FROM now_in`,
		sandboxID, int64(pid), seen.Seconds(), grace.Seconds()).Scan(&inUse, &secs, &claimed)
	return inUse, time.Duration(secs * float64(time.Second)), claimed, err
}
