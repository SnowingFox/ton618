package db

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	migrationLockID int64 = 618000618

	// DefaultMigrationLockTimeout bounds how long any single DDL lock acquisition may wait
	// before PostgreSQL aborts it (SQLSTATE 55P03) and releases its place in the lock queue,
	// preventing rolling deployments from piling up blocked queries behind an ALTER TABLE.
	DefaultMigrationLockTimeout = 5 * time.Second

	// DefaultMigrationMaxAttempts is the total number of attempts (1 initial + 5 retries)
	// before failing a migration due to lock contention (55P03 / 40P01).
	DefaultMigrationMaxAttempts = 6

	// DefaultMigrationRetryBaseDelay is the initial backoff before retrying a lock-contended
	// migration or statement, allowing queued application traffic to drain.
	DefaultMigrationRetryBaseDelay = 250 * time.Millisecond

	// DefaultMigrationRetryMaxDelay caps exponential backoff between lock retries.
	DefaultMigrationRetryMaxDelay = 4 * time.Second

	pgCodeLockNotAvailable = "55P03"
	pgCodeDeadlockDetected = "40P01"
)

// MigrateOptions configures lock safety and retry behavior for DB.MigrateWithOptions.
type MigrateOptions struct {
	// LockTimeout sets PostgreSQL lock_timeout per migration attempt (<=0 uses DefaultMigrationLockTimeout).
	LockTimeout time.Duration
	// MaxAttempts is the maximum number of execution attempts on transient lock contention
	// (<=0 uses DefaultMigrationMaxAttempts; 1 disables retries).
	MaxAttempts int
	// RetryBaseDelay is the initial exponential backoff delay (<=0 uses DefaultMigrationRetryBaseDelay).
	RetryBaseDelay time.Duration
	// RetryMaxDelay caps exponential backoff delay (<=0 uses DefaultMigrationRetryMaxDelay).
	RetryMaxDelay time.Duration
	// Logf optionally logs retry notices during lock contention.
	Logf func(format string, args ...any)
}

// DefaultMigrateOptions returns the production-safe defaults for database migrations.
func DefaultMigrateOptions() MigrateOptions {
	return MigrateOptions{
		LockTimeout:    DefaultMigrationLockTimeout,
		MaxAttempts:    DefaultMigrationMaxAttempts,
		RetryBaseDelay: DefaultMigrationRetryBaseDelay,
		RetryMaxDelay:  DefaultMigrationRetryMaxDelay,
	}
}

func normalizeMigrateOptions(opts MigrateOptions) MigrateOptions {
	if opts.LockTimeout <= 0 {
		opts.LockTimeout = DefaultMigrationLockTimeout
	}
	if opts.MaxAttempts <= 0 {
		opts.MaxAttempts = DefaultMigrationMaxAttempts
	}
	if opts.RetryBaseDelay <= 0 {
		opts.RetryBaseDelay = DefaultMigrationRetryBaseDelay
	}
	if opts.RetryMaxDelay <= 0 {
		opts.RetryMaxDelay = DefaultMigrationRetryMaxDelay
	}
	if opts.RetryMaxDelay < opts.RetryBaseDelay {
		opts.RetryMaxDelay = opts.RetryBaseDelay
	}
	return opts
}

// Migrate executes all embedded SQL migrations in lexicographical order using
// DefaultMigrateOptions (SET LOCAL lock_timeout with bounded retry/backoff and
// non-transactional execution for `-- +migrate no-transaction` / CONCURRENTLY DDL),
// tracking applied versions in schema_migrations.
func (d *DB) Migrate(ctx context.Context) error {
	return d.MigrateWithOptions(ctx, DefaultMigrateOptions())
}

// MigrateWithOptions executes all embedded SQL migrations with custom lock/retry options.
func (d *DB) MigrateWithOptions(ctx context.Context, opts MigrateOptions) error {
	return d.migrateFS(ctx, migrationsFS, "migrations", opts)
}

func (d *DB) migrateFS(ctx context.Context, fsys fs.FS, dir string, opts MigrateOptions) error {
	opts = normalizeMigrateOptions(opts)

	conn, err := d.pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("acquire migration connection: %w", err)
	}
	defer conn.Release()

	// Serialize concurrent migrations across multiple processes using non-blocking
	// pg_try_advisory_lock polling so waiting callers do not hold an open Postgres VirtualXID
	// that would deadlock against a running CREATE INDEX CONCURRENTLY migration (YM-2).
	for {
		var locked bool
		if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", migrationLockID).Scan(&locked); err != nil {
			return fmt.Errorf("acquire migration advisory lock: %w", err)
		}
		if locked {
			break
		}
		if err := sleepContext(ctx, 50*time.Millisecond); err != nil {
			return fmt.Errorf("acquire migration advisory lock: %w", err)
		}
	}
	defer func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = conn.Exec(cleanCtx, "RESET lock_timeout")
		_, _ = conn.Exec(cleanCtx, "SELECT pg_advisory_unlock($1)", migrationLockID)
	}()

	if _, err := conn.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version    TEXT PRIMARY KEY,
			applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)
	`); err != nil {
		return fmt.Errorf("ensure schema_migrations table: %w", err)
	}

	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return fmt.Errorf("read embedded migrations: %w", err)
	}

	var files []string
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		files = append(files, entry.Name())
	}
	sort.Strings(files)

	for _, name := range files {
		var alreadyApplied bool
		err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = $1)`, name).Scan(&alreadyApplied)
		if err != nil {
			return fmt.Errorf("check migration %s: %w", name, err)
		}
		if alreadyApplied {
			continue
		}

		sqlPath := name
		if dir != "" && dir != "." {
			sqlPath = dir + "/" + name
		}
		sqlBytes, err := fs.ReadFile(fsys, sqlPath)
		if err != nil {
			return fmt.Errorf("read migration %s: %w", name, err)
		}
		sqlText := string(sqlBytes)

		if isNonTransactionalMigration(sqlText) {
			if err := applyNonTransactionalMigration(ctx, conn, name, sqlText, opts); err != nil {
				return err
			}
			continue
		}
		if err := applyTransactionalMigration(ctx, conn, name, sqlText, opts); err != nil {
			return err
		}
	}

	return nil
}

func applyTransactionalMigration(ctx context.Context, conn *pgxpool.Conn, name, sqlText string, opts MigrateOptions) error {
	setLockSQL := lockTimeoutSQL(opts.LockTimeout, true)

	for attempt := 1; attempt <= opts.MaxAttempts; attempt++ {
		err := execTransactionalAttempt(ctx, conn, name, setLockSQL, sqlText)
		if err == nil {
			return nil
		}
		if !isLockContentionError(err) || attempt == opts.MaxAttempts {
			if isLockContentionError(err) {
				return fmt.Errorf("apply migration %s (lock contention after %d attempt(s), lock_timeout=%s): %w",
					name, attempt, opts.LockTimeout, err)
			}
			return fmt.Errorf("apply migration %s: %w", name, err)
		}
		delay := retryDelay(attempt, opts.RetryBaseDelay, opts.RetryMaxDelay)
		if opts.Logf != nil {
			opts.Logf("migration %s hit lock contention (attempt %d/%d, lock_timeout=%s); retrying in %s: %v",
				name, attempt, opts.MaxAttempts, opts.LockTimeout, delay, err)
		}
		if sleepErr := sleepContext(ctx, delay); sleepErr != nil {
			return fmt.Errorf("apply migration %s (cancelled waiting to retry lock contention): %w", name, sleepErr)
		}
	}
	return nil
}

func execTransactionalAttempt(ctx context.Context, conn *pgxpool.Conn, name, setLockSQL, sqlText string) error {
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	rollback := func() {
		rbCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(rbCtx)
	}

	if _, err := tx.Exec(ctx, setLockSQL); err != nil {
		rollback()
		return fmt.Errorf("set local lock_timeout: %w", err)
	}
	if _, err := tx.Exec(ctx, sqlText); err != nil {
		rollback()
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations (version) VALUES ($1)`, name); err != nil {
		rollback()
		return fmt.Errorf("record version: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

func applyNonTransactionalMigration(ctx context.Context, conn *pgxpool.Conn, name, sqlText string, opts MigrateOptions) error {
	stmts := splitSQLStatements(sqlText)

	if _, err := conn.Exec(ctx, lockTimeoutSQL(opts.LockTimeout, false)); err != nil {
		return fmt.Errorf("set lock_timeout for non-transactional migration %s: %w", name, err)
	}
	defer func() {
		resetCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = conn.Exec(resetCtx, "RESET lock_timeout")
	}()

	for i, stmt := range stmts {
		for attempt := 1; attempt <= opts.MaxAttempts; attempt++ {
			err := dropInvalidConcurrentIndex(ctx, conn, stmt)
			if err == nil {
				_, err = conn.Exec(ctx, stmt)
			}
			if err == nil {
				break
			}
			if !isLockContentionError(err) || attempt == opts.MaxAttempts {
				if isLockContentionError(err) {
					return fmt.Errorf("apply non-transactional migration %s statement %d/%d (lock contention after %d attempt(s), lock_timeout=%s): %w",
						name, i+1, len(stmts), attempt, opts.LockTimeout, err)
				}
				return fmt.Errorf("apply non-transactional migration %s statement %d/%d: %w", name, i+1, len(stmts), err)
			}
			delay := retryDelay(attempt, opts.RetryBaseDelay, opts.RetryMaxDelay)
			if opts.Logf != nil {
				opts.Logf("migration %s statement %d/%d hit lock contention (attempt %d/%d, lock_timeout=%s); retrying in %s: %v",
					name, i+1, len(stmts), attempt, opts.MaxAttempts, opts.LockTimeout, delay, err)
			}
			if sleepErr := sleepContext(ctx, delay); sleepErr != nil {
				return fmt.Errorf("apply non-transactional migration %s statement %d/%d (cancelled waiting to retry lock contention): %w",
					name, i+1, len(stmts), sleepErr)
			}
		}
	}

	// Reset lock_timeout before recording schema_migrations so a custom SET lock_timeout inside
	// the migration cannot affect version bookkeeping (the outer defer still covers early returns).
	if _, err := conn.Exec(ctx, "RESET lock_timeout"); err != nil {
		return fmt.Errorf("reset lock_timeout after non-transactional migration %s: %w", name, err)
	}
	if _, err := conn.Exec(ctx, `INSERT INTO schema_migrations (version) VALUES ($1) ON CONFLICT (version) DO NOTHING`, name); err != nil {
		return fmt.Errorf("record non-transactional migration %s: %w", name, err)
	}
	return nil
}

// dropInvalidConcurrentIndex cleans up a leftover INVALID index stub (indisvalid = false)
// before running `CREATE [UNIQUE] INDEX CONCURRENTLY [IF NOT EXISTS] <name> ON ...`.
// Without this, PostgreSQL's `IF NOT EXISTS` silently skips an invalid index left behind by an
// earlier interrupted or lock-timed-out concurrent build. Valid indexes are never touched.
func dropInvalidConcurrentIndex(ctx context.Context, conn *pgxpool.Conn, stmt string) error {
	schema, idxName, ok := extractConcurrentIndexTarget(stmt)
	if !ok {
		return nil
	}
	var nsp, rel string
	var err error
	if schema != "" {
		err = conn.QueryRow(ctx, `
			SELECT n.nspname, c.relname
			FROM pg_class c
			JOIN pg_namespace n ON n.oid = c.relnamespace
			JOIN pg_index i ON i.indexrelid = c.oid
			WHERE n.nspname = $1 AND c.relname = $2 AND NOT i.indisvalid
			LIMIT 1
		`, schema, idxName).Scan(&nsp, &rel)
	} else {
		err = conn.QueryRow(ctx, `
			SELECT n.nspname, c.relname
			FROM pg_class c
			JOIN pg_namespace n ON n.oid = c.relnamespace
			JOIN pg_index i ON i.indexrelid = c.oid
			WHERE n.nspname = ANY(current_schemas(false)) AND c.relname = $1 AND NOT i.indisvalid
			ORDER BY array_position(current_schemas(false), n.nspname)
			LIMIT 1
		`, idxName).Scan(&nsp, &rel)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("check invalid concurrent index %s: %w", idxName, err)
	}
	_, err = conn.Exec(ctx, "DROP INDEX CONCURRENTLY IF EXISTS "+pgx.Identifier{nsp, rel}.Sanitize())
	return err
}

func lockTimeoutSQL(d time.Duration, local bool) string {
	ms := d.Milliseconds()
	if ms < 1 {
		// In PostgreSQL, lock_timeout = '0ms' disables the timeout completely.
		ms = 1
	}
	if local {
		return fmt.Sprintf("SET LOCAL lock_timeout = '%dms'", ms)
	}
	return fmt.Sprintf("SET lock_timeout = '%dms'", ms)
}

func isLockContentionError(err error) bool {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return false
	}
	return pgErr.Code == pgCodeLockNotAvailable || pgErr.Code == pgCodeDeadlockDetected
}

func retryDelay(attempt int, base, maxDelay time.Duration) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	d := base
	for i := 1; i < attempt; i++ {
		if d >= maxDelay/2 {
			return maxDelay
		}
		d *= 2
	}
	if d > maxDelay {
		return maxDelay
	}
	return d
}

func sleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
