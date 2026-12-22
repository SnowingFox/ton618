package db

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// AdvisoryLockHolder returns the database session that holds the session lock id in this database,
// 0 when nobody does.
func (d *DB) AdvisoryLockHolder(ctx context.Context, id int64) (session int32, err error) {
	err = d.pool.QueryRow(ctx, `
		SELECT pid FROM pg_locks
		WHERE locktype = 'advisory' AND granted AND objsubid = 1
			AND database = (SELECT oid FROM pg_database WHERE datname = current_database())
			AND classid = (($1::bigint >> 32) & 4294967295)::oid
			AND objid = ($1::bigint & 4294967295)::oid
		LIMIT 1
	`, id).Scan(&session)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return 0, fmt.Errorf("look up the holder of lock %d: %w", id, err)
	}
	return session, nil
}
