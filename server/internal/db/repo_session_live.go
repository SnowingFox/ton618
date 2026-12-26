package db

import (
	"context"
	"time"
)

// UserSessionLive reports whether the user's session with this sid (stable across rotations) has neither ended nor expired.
func (d *DB) UserSessionLive(ctx context.Context, userID, sid string, now time.Time) (bool, error) {
	var live bool
	err := d.pool.QueryRow(ctx, `SELECT EXISTS (
		SELECT 1 FROM sessions
		WHERE user_id = $1 AND COALESCE(NULLIF(sid, ''), id) = $2 AND revoked_at IS NULL AND expires_at > $3
	)`, userID, sid, now.UTC()).Scan(&live)
	return live, err
}
