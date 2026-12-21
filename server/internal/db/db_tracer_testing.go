package db

import (
	"context"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SnowingFox/ton618/server/internal/config"
)

// OpenTraced is Open with a pgx query tracer, for cost measurements in tests only (TON-338):
// it counts the SQL statements a request runs. It refuses outside a test binary and, like Open,
// refuses any database that is not a test database.
func OpenTraced(ctx context.Context, dsn string, tracer pgx.QueryTracer) (*DB, error) {
	if !testing.Testing() {
		return nil, fmt.Errorf("OpenTraced is for tests only")
	}
	if err := config.CheckTestDatabaseURL(dsn); err != nil {
		return nil, fmt.Errorf("refusing to open a non-test database from a test binary: %w", err)
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse database url: %w", err)
	}
	cfg.ConnConfig.Tracer = tracer
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("create pgx pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping postgres: %w", err)
	}
	return &DB{pool: pool}, nil
}
