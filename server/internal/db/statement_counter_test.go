package db

import (
	"context"
	"sync/atomic"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SnowingFox/ton618/server/internal/config"
)

// StatementCounter counts every statement a pool sends (BEGIN, SET, queries, COMMIT/ROLLBACK).
// Tests use it to measure the database cost of background work (TON-342 sweep budget).
type StatementCounter struct{ n atomic.Int64 }

// Count returns the number of statements sent so far.
func (c *StatementCounter) Count() int64 { return c.n.Load() }

func (c *StatementCounter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	c.n.Add(1)
	return ctx
}

func (c *StatementCounter) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// OpenCounted opens a test database whose pool counts statements (test files only).
func OpenCounted(ctx context.Context, dsn string) (*DB, *StatementCounter, error) {
	if err := config.CheckTestDatabaseURL(dsn); err != nil {
		return nil, nil, err
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, nil, err
	}
	counter := &StatementCounter{}
	cfg.ConnConfig.Tracer = counter
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, nil, err
	}
	return &DB{pool: pool}, counter, nil
}
