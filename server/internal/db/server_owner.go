package db

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// LockSessions returns the database sessions that hold the session lock id in this database, and
// the ones that wait for it.
func (d *DB) LockSessions(ctx context.Context, id int64) (holding, waiting []int32, err error) {
	rows, err := d.pool.Query(ctx, `
		SELECT pid, granted FROM pg_locks
		WHERE locktype = 'advisory' AND objsubid = 1
			AND database = (SELECT oid FROM pg_database WHERE datname = current_database())
			AND classid = (($1::bigint >> 32) & 4294967295)::oid
			AND objid = ($1::bigint & 4294967295)::oid
	`, id)
	if err != nil {
		return nil, nil, fmt.Errorf("look up lock %d: %w", id, err)
	}
	defer rows.Close()
	for rows.Next() {
		var pid int32
		var granted bool
		if err := rows.Scan(&pid, &granted); err != nil {
			return nil, nil, fmt.Errorf("look up lock %d: %w", id, err)
		}
		if granted {
			holding = append(holding, pid)
		} else {
			waiting = append(waiting, pid)
		}
	}
	return holding, waiting, rows.Err()
}

// NoticeLostHost makes Postgres check this connection, so a session lock of a computer that is gone
// is free after about a minute. By default that takes two hours.
func NoticeLostHost(ctx context.Context, conn *pgx.Conn) error {
	_, err := conn.Exec(ctx, `SELECT set_config('tcp_keepalives_idle', '30', false),
		set_config('tcp_keepalives_interval', '10', false), set_config('tcp_keepalives_count', '3', false)`)
	if err != nil {
		return fmt.Errorf("set the connection's keepalive: %w", err)
	}
	return nil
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
