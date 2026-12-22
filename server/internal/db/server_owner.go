package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// LockHolder is the database session that holds an advisory lock.
type LockHolder struct {
	PID int32
	// Quiet is how long the session has sent nothing. A server that died without closing its
	// connection (a lost host) can keep a lock for hours.
	Quiet time.Duration
}

// AdvisoryLockHolder returns who holds the session lock id in this database, nil when it is free.
func (d *DB) AdvisoryLockHolder(ctx context.Context, id int64) (*LockHolder, error) {
	var h LockHolder
	var quietSeconds float64
	err := d.pool.QueryRow(ctx, `
		SELECT a.pid, COALESCE(EXTRACT(EPOCH FROM clock_timestamp() - a.state_change), 0)::float8
		FROM pg_locks l JOIN pg_stat_activity a ON a.pid = l.pid
		WHERE l.locktype = 'advisory' AND l.granted AND l.objsubid = 1
			AND l.database = (SELECT oid FROM pg_database WHERE datname = current_database())
			AND l.classid = (($1::bigint >> 32) & 4294967295)::oid
			AND l.objid = ($1::bigint & 4294967295)::oid
		LIMIT 1
	`, id).Scan(&h.PID, &quietSeconds)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("look up the holder of lock %d: %w", id, err)
	}
	h.Quiet = time.Duration(quietSeconds * float64(time.Second))
	return &h, nil
}

// HasActiveTurns reports whether a turn is stored as running or queued. It works on a database
// that has no tables yet.
func (d *DB) HasActiveTurns(ctx context.Context) (bool, error) {
	var exists bool
	if err := d.pool.QueryRow(ctx, `SELECT to_regclass('turns') IS NOT NULL`).Scan(&exists); err != nil || !exists {
		return false, err
	}
	var active bool
	err := d.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM turns WHERE status IN ('running', 'queued'))`).Scan(&active)
	return active, err
}
