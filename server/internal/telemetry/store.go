package telemetry

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SnowingFox/ton618/server/internal/config"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// migrationLockID serializes telemetry migrations across processes (main DB uses 618000618).
const migrationLockID int64 = 618000619

// Store is the telemetry database (separate from user data).
type Store struct {
	pool     *pgxpool.Pool
	database string
}

// Open connects to the telemetry database, creating it first when it does not exist (via the
// `postgres` maintenance database on the same server), and applies the embedded migrations.
func Open(ctx context.Context, dsn string) (*Store, error) {
	if testing.Testing() {
		// TON-193: a test binary only ever opens (or auto-creates) a test database.
		if err := config.CheckTestDatabaseURL(dsn); err != nil {
			return nil, fmt.Errorf("refusing to open a non-test telemetry database from a test binary: %w", err)
		}
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse telemetry database url: %w", err)
	}
	cfg.MinConns = 0
	cfg.MaxConnLifetime = 30 * time.Minute
	cfg.MaxConnIdleTime = 5 * time.Minute
	if cfg.ConnConfig.RuntimeParams == nil {
		cfg.ConnConfig.RuntimeParams = map[string]string{}
	}
	cfg.ConnConfig.RuntimeParams["timezone"] = "UTC"

	pool, err := connectPool(ctx, cfg)
	if err != nil && isMissingDatabase(err) {
		if cerr := createDatabase(ctx, cfg.ConnConfig); cerr != nil {
			return nil, cerr
		}
		pool, err = connectPool(ctx, cfg)
	}
	if err != nil {
		return nil, fmt.Errorf("connect telemetry database %q: %w", cfg.ConnConfig.Database, err)
	}
	s := &Store{pool: pool, database: cfg.ConnConfig.Database}
	if err := s.Migrate(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return s, nil
}

func connectPool(ctx context.Context, cfg *pgxpool.Config) (*pgxpool.Pool, error) {
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}

func isMissingDatabase(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "3D000" // invalid_catalog_name
}

// createDatabase runs CREATE DATABASE for target.Database through the maintenance database.
// A concurrent creator winning the race is not an error.
func createDatabase(ctx context.Context, target *pgx.ConnConfig) error {
	name := target.Database
	if name == "" {
		return errors.New("telemetry database url has no database name")
	}
	var lastErr error
	for _, maint := range []string{"postgres", "template1"} {
		mc := target.Copy()
		mc.Database = maint
		conn, err := pgx.ConnectConfig(ctx, mc)
		if err != nil {
			lastErr = err
			continue
		}
		_, err = conn.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize())
		_ = conn.Close(context.Background())
		var pgErr *pgconn.PgError
		if err == nil || (errors.As(err, &pgErr) && (pgErr.Code == "42P04" || pgErr.Code == "23505")) {
			return nil
		}
		return fmt.Errorf("create telemetry database %q: %w", name, err)
	}
	return fmt.Errorf("create telemetry database %q: connect maintenance database: %w", name, lastErr)
}

// Database returns the telemetry database name.
func (s *Store) Database() string { return s.database }

// Pool exposes the underlying pool (tests, health checks).
func (s *Store) Pool() *pgxpool.Pool { return s.pool }

// Ping verifies connectivity.
func (s *Store) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

// Close releases all connections.
func (s *Store) Close() {
	if s != nil && s.pool != nil {
		s.pool.Close()
	}
}

// Migrate applies embedded migrations in lexicographic order, tracking versions in the
// telemetry database's own schema_migrations table. Safe to call repeatedly and concurrently.
func (s *Store) Migrate(ctx context.Context) error {
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("acquire telemetry migration connection: %w", err)
	}
	defer conn.Release()

	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", migrationLockID); err != nil {
		return fmt.Errorf("acquire telemetry migration lock: %w", err)
	}
	defer func() {
		_, _ = conn.Exec(context.Background(), "SELECT pg_advisory_unlock($1)", migrationLockID)
	}()

	if _, err := conn.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version    TEXT PRIMARY KEY,
			applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)
	`); err != nil {
		return fmt.Errorf("ensure telemetry schema_migrations: %w", err)
	}

	entries, err := fs.ReadDir(migrationsFS, "migrations")
	if err != nil {
		return fmt.Errorf("read telemetry migrations: %w", err)
	}
	var files []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") {
			files = append(files, e.Name())
		}
	}
	sort.Strings(files)

	for _, name := range files {
		var applied bool
		if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = $1)`, name).Scan(&applied); err != nil {
			return fmt.Errorf("check telemetry migration %s: %w", name, err)
		}
		if applied {
			continue
		}
		sqlBytes, err := migrationsFS.ReadFile("migrations/" + name)
		if err != nil {
			return fmt.Errorf("read telemetry migration %s: %w", name, err)
		}
		tx, err := conn.BeginTx(ctx, pgx.TxOptions{})
		if err != nil {
			return fmt.Errorf("begin telemetry migration %s: %w", name, err)
		}
		if _, err := tx.Exec(ctx, string(sqlBytes)); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("apply telemetry migration %s: %w", name, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations (version) VALUES ($1)`, name); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("record telemetry migration %s: %w", name, err)
		}
		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("commit telemetry migration %s: %w", name, err)
		}
	}
	return nil
}

// RetentionResult counts rows deleted by a retention pass.
type RetentionResult struct {
	Events, Spans, Metrics, Gateway, Audit, Runs int64
}

// Total is the number of rows deleted.
func (r RetentionResult) Total() int64 {
	return r.Events + r.Spans + r.Metrics + r.Gateway + r.Audit + r.Runs
}

// DefaultRetentionDays applies when the configured retention is not positive.
const DefaultRetentionDays = 30

// MetricsRetentionDays caps machine metric samples (high volume) regardless of the global setting.
const MetricsRetentionDays = 7

// RetentionCutoffs returns the cutoffs for a retention of days (≤0 = DefaultRetentionDays):
// everything older than now-days, metric samples older than now-min(days, 7).
func RetentionCutoffs(now time.Time, days int) (cutoff, metricsCutoff time.Time) {
	if days <= 0 {
		days = DefaultRetentionDays
	}
	metricDays := days
	if metricDays > MetricsRetentionDays {
		metricDays = MetricsRetentionDays
	}
	return now.Add(-time.Duration(days) * 24 * time.Hour), now.Add(-time.Duration(metricDays) * 24 * time.Hour)
}

// DeleteBefore removes rows older than cutoff (machine metrics: older than metricsCutoff).
func (s *Store) DeleteBefore(ctx context.Context, cutoff, metricsCutoff time.Time) (RetentionResult, error) {
	var res RetentionResult
	steps := []struct {
		sql string
		at  time.Time
		n   *int64
	}{
		{`DELETE FROM events WHERE time < $1`, cutoff, &res.Events},
		{`DELETE FROM spans WHERE start_time < $1`, cutoff, &res.Spans},
		{`DELETE FROM machine_metrics WHERE time < $1`, metricsCutoff, &res.Metrics},
		{`DELETE FROM gateway_requests WHERE time < $1`, cutoff, &res.Gateway},
		{`DELETE FROM audit_log WHERE time < $1`, cutoff, &res.Audit},
		{`DELETE FROM runs WHERE started_at < $1`, cutoff, &res.Runs},
	}
	var errs []error
	for _, st := range steps {
		tag, err := s.pool.Exec(ctx, st.sql, st.at)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		*st.n = tag.RowsAffected()
	}
	return res, errors.Join(errs...)
}

// ApplyRetention deletes rows older than the retention window ending now.
func (s *Store) ApplyRetention(ctx context.Context, days int) (RetentionResult, error) {
	cutoff, metricsCutoff := RetentionCutoffs(time.Now().UTC(), days)
	return s.DeleteBefore(ctx, cutoff, metricsCutoff)
}
