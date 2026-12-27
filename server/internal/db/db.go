package db

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SnowingFox/ton618/server/internal/config"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// ErrNotFound is returned when a requested database row does not exist.
var ErrNotFound = errors.New("record not found")

// DB wraps a pgxpool.Pool and exposes typed repositories for ton618.
type DB struct {
	pool   *pgxpool.Pool
	sealer SecretSealer // set once at startup (SetSecretSealer); nil = plaintext
	// flowIdleAfter, flowQuietAfter and flowReadyAfter override the environment's idle windows
	// once flowIdleSet (SetFlowIdleWindows).
	flowIdleAfter  atomic.Int64
	flowQuietAfter atomic.Int64
	flowReadyAfter atomic.Int64
	flowIdleSet    atomic.Bool
	// onFlowDirty marks flows for the server's flow reconciler (SetOnFlowDirty, TON-350).
	onFlowDirty atomic.Pointer[FlowDirtyFunc]
	// onProvider says whether an address is on the server's code provider (SetOnProvider, TON-534).
	onProvider atomic.Pointer[func(repoURL string) bool]
}

// Open creates a pooled PostgreSQL connection and verifies connectivity. Inside a test binary it
// refuses any database that is not a test database (config.CheckTestDatabaseURL, TON-193), before
// connecting, so no test can migrate or write the live local database.
func Open(ctx context.Context, dsn string) (*DB, error) {
	if testing.Testing() {
		if err := config.CheckTestDatabaseURL(dsn); err != nil {
			return nil, fmt.Errorf("refusing to open a non-test database from a test binary: %w", err)
		}
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse database url: %w", err)
	}
	if cfg.MaxConns == 0 {
		cfg.MaxConns = 16
	}
	cfg.MinConns = 1
	cfg.MaxConnLifetime = 30 * time.Minute
	cfg.MaxConnIdleTime = 5 * time.Minute
	// Compiling a query (jit) pays off after seconds of work. Ours take milliseconds, and compiling one of them took 500.
	if _, set := cfg.ConnConfig.RuntimeParams["jit"]; !set {
		cfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
			_, err := conn.Exec(ctx, "SET jit = off")
			return err
		}
	}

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

// Close releases all pooled database connections.
func (d *DB) Close() {
	if d != nil && d.pool != nil {
		d.pool.Close()
	}
}

// Pool exposes the underlying pgxpool.Pool for advanced queries or health checks.
func (d *DB) Pool() *pgxpool.Pool {
	return d.pool
}

// Ping verifies database connectivity.
func (d *DB) Ping(ctx context.Context) error {
	return d.pool.Ping(ctx)
}

func mapNotFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func nullableString(s string) *string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return &s
}

func derefString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
