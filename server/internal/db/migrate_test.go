package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/SnowingFox/ton618/server/internal/testdb"
)

func TestIsNonTransactionalMigration(t *testing.T) {
	cases := []struct {
		name string
		sql  string
		want bool
	}{
		{
			name: "plain transactional DDL",
			sql:  "ALTER TABLE threads ADD COLUMN IF NOT EXISTS x TEXT;\nCREATE INDEX IF NOT EXISTS idx_x ON threads (x);",
			want: false,
		},
		{
			name: "explicit directive at top",
			sql:  "-- +migrate no-transaction\nUPDATE foo SET bar = 1;",
			want: true,
		},
		{
			name: "explicit directive compact and uppercase after comments",
			sql:  "-- 074_backfill.sql\n--+MIGRATE NO-TRANSACTION (batched backfill)\nUPDATE foo SET bar = 1;",
			want: true,
		},
		{
			name: "directive mentioned in prose comment is ignored",
			sql:  "-- Do not use +migrate no-transaction unless required\nALTER TABLE threads ADD COLUMN x TEXT;",
			want: false,
		},
		{
			name: "directive inside string literal is ignored",
			sql:  "INSERT INTO notes (body) VALUES ('\n-- +migrate no-transaction\n');",
			want: false,
		},
		{
			name: "auto-detect CREATE INDEX CONCURRENTLY",
			sql:  "CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_threads_x ON threads (x);",
			want: true,
		},
		{
			name: "auto-detect CREATE UNIQUE INDEX CONCURRENTLY",
			sql:  "-- comment\ncreate unique index concurrently idx_u on threads (x);",
			want: true,
		},
		{
			name: "auto-detect DROP INDEX CONCURRENTLY",
			sql:  "DROP INDEX CONCURRENTLY IF EXISTS idx_old;",
			want: true,
		},
		{
			name: "auto-detect REINDEX CONCURRENTLY",
			sql:  "REINDEX (VERBOSE) INDEX CONCURRENTLY idx_threads_x;",
			want: true,
		},
		{
			name: "CONCURRENTLY in comment or string literal does not trigger",
			sql:  "-- CREATE INDEX CONCURRENTLY idx_c ON threads (x);\nSELECT 'CREATE INDEX CONCURRENTLY';",
			want: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isNonTransactionalMigration(tc.sql); got != tc.want {
				t.Fatalf("isNonTransactionalMigration() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSplitSQLStatements(t *testing.T) {
	script := `
-- +migrate no-transaction
-- Leading comment with ; semicolon
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_a ON foo (a);
/* nested /* block ; comment */ still comment */
INSERT INTO foo (a, b) VALUES ('semi;colon''s', E'esc\';semi\\');
DO $body$
BEGIN
    UPDATE foo SET a = 'x;y';
END
$body$;
CREATE INDEX CONCURRENTLY IF NOT EXISTS "idx;b" ON foo (b) WHERE a <> $1;
-- trailing comment only;
`
	stmts := splitSQLStatements(script)
	if len(stmts) != 4 {
		t.Fatalf("expected 4 statements, got %d:\n%#v", len(stmts), stmts)
	}
	if !strings.Contains(stmts[0], "CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_a") {
		t.Fatalf("unexpected stmt[0]: %q", stmts[0])
	}
	if !strings.Contains(stmts[1], `E'esc\';semi\\'`) {
		t.Fatalf("unexpected stmt[1]: %q", stmts[1])
	}
	if !strings.HasPrefix(stmts[2], "DO $body$") || !strings.HasSuffix(stmts[2], "$body$") {
		t.Fatalf("unexpected stmt[2]: %q", stmts[2])
	}
	if !strings.Contains(stmts[3], `"idx;b"`) || !strings.Contains(stmts[3], "$1") {
		t.Fatalf("unexpected stmt[3]: %q", stmts[3])
	}
}

func TestExtractConcurrentIndexTarget(t *testing.T) {
	cases := []struct {
		stmt       string
		wantSchema string
		wantName   string
		wantOK     bool
	}{
		{
			stmt:       "CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_foo ON threads (id)",
			wantSchema: "",
			wantName:   "idx_foo",
			wantOK:     true,
		},
		{
			stmt:       `CREATE UNIQUE INDEX CONCURRENTLY "MixedCase" ON public.threads (id)`,
			wantSchema: "",
			wantName:   "MixedCase",
			wantOK:     true,
		},
		{
			stmt:       "CREATE /* c */ INDEX CONCURRENTLY IF NOT EXISTS MySchema.Idx_Bar ON ONLY MySchema.threads (id)",
			wantSchema: "myschema",
			wantName:   "idx_bar",
			wantOK:     true,
		},
		{
			stmt:   "CREATE INDEX CONCURRENTLY ON threads (id)",
			wantOK: false,
		},
		{
			stmt:   "DROP INDEX CONCURRENTLY IF EXISTS idx_foo",
			wantOK: false,
		},
		{
			stmt:   "CREATE INDEX IF NOT EXISTS idx_foo ON threads (id)",
			wantOK: false,
		},
	}
	for _, tc := range cases {
		schema, name, ok := extractConcurrentIndexTarget(tc.stmt)
		if ok != tc.wantOK || schema != tc.wantSchema || name != tc.wantName {
			t.Fatalf("extractConcurrentIndexTarget(%q) = (%q, %q, %v), want (%q, %q, %v)",
				tc.stmt, schema, name, ok, tc.wantSchema, tc.wantName, tc.wantOK)
		}
	}
}

func TestLockTimeoutSQLAndRetryHelpers(t *testing.T) {
	if got := lockTimeoutSQL(5*time.Second, true); got != "SET LOCAL lock_timeout = '5000ms'" {
		t.Fatalf("got %q", got)
	}
	if got := lockTimeoutSQL(5*time.Second, false); got != "SET lock_timeout = '5000ms'" {
		t.Fatalf("got %q", got)
	}
	// Sub-millisecond durations must clamp to 1ms, never 0ms (which disables lock_timeout in Postgres).
	if got := lockTimeoutSQL(100*time.Microsecond, true); got != "SET LOCAL lock_timeout = '1ms'" {
		t.Fatalf("sub-ms clamp failed: %q", got)
	}

	if got := retryDelay(1, 250*time.Millisecond, 4*time.Second); got != 250*time.Millisecond {
		t.Fatalf("attempt 1 delay = %s", got)
	}
	if got := retryDelay(2, 250*time.Millisecond, 4*time.Second); got != 500*time.Millisecond {
		t.Fatalf("attempt 2 delay = %s", got)
	}
	if got := retryDelay(10, 250*time.Millisecond, 4*time.Second); got != 4*time.Second {
		t.Fatalf("attempt 10 delay = %s, want cap 4s", got)
	}

	if !isLockContentionError(&pgconn.PgError{Code: pgCodeLockNotAvailable}) {
		t.Fatal("expected 55P03 to be treated as lock contention")
	}
	if !isLockContentionError(&pgconn.PgError{Code: pgCodeDeadlockDetected}) {
		t.Fatal("expected 40P01 to be treated as lock contention")
	}
	if isLockContentionError(&pgconn.PgError{Code: "42601"}) {
		t.Fatal("syntax error must not be treated as lock contention")
	}
	if isLockContentionError(context.DeadlineExceeded) {
		t.Fatal("context.DeadlineExceeded must not be treated as lock contention")
	}
}

func openIsolatedMigrationDB(t *testing.T) (*DB, string) {
	t.Helper()
	dsn := testdb.DSN(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	store, err := Open(ctx, dsn)
	if err != nil {
		t.Skipf("skipping postgres migration test (unreachable at %s): %v", dsn, err)
	}
	t.Cleanup(func() { store.Close() })

	schema := fmt.Sprintf("ton281_%d", time.Now().UnixNano())
	if _, err := store.Pool().Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatalf("CREATE SCHEMA %s: %v", schema, err)
	}
	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanCancel()
		_, _ = store.Pool().Exec(cleanCtx, "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
	})

	// Open a pool scoped to the isolated schema so schema_migrations and tables stay completely
	// separate from public.schema_migrations.
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	scopedDSN := dsn + sep + "search_path=" + schema
	scoped, err := Open(ctx, scopedDSN)
	if err != nil {
		t.Fatalf("Open scoped schema %s: %v", schema, err)
	}
	t.Cleanup(func() { scoped.Close() })
	return scoped, schema
}

func TestMigrateLockTimeoutFailsFastUnderContention(t *testing.T) {
	store, schema := openIsolatedMigrationDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if _, err := store.Pool().Exec(ctx, "CREATE TABLE lock_target (id TEXT PRIMARY KEY)"); err != nil {
		t.Fatalf("create lock_target: %v", err)
	}

	// Hold an ACCESS SHARE lock in another transaction to block ALTER TABLE's ACCESS EXCLUSIVE lock.
	holderTx, err := store.Pool().Begin(ctx)
	if err != nil {
		t.Fatalf("begin holder tx: %v", err)
	}
	defer func() { _ = holderTx.Rollback(context.Background()) }()
	if _, err := holderTx.Exec(ctx, fmt.Sprintf("LOCK TABLE %s.lock_target IN ACCESS SHARE MODE", schema)); err != nil {
		t.Fatalf("lock table: %v", err)
	}

	fsys := fstest.MapFS{
		"m/001_alter_locked.sql": &fstest.MapFile{
			Data: []byte("ALTER TABLE lock_target ADD COLUMN IF NOT EXISTS note TEXT NOT NULL DEFAULT '';"),
		},
	}

	var retries int
	opts := MigrateOptions{
		LockTimeout:    100 * time.Millisecond,
		MaxAttempts:    2,
		RetryBaseDelay: 30 * time.Millisecond,
		RetryMaxDelay:  60 * time.Millisecond,
		Logf: func(format string, args ...any) {
			retries++
		},
	}

	start := time.Now()
	err = store.migrateFS(ctx, fsys, "m", opts)
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("expected lock_timeout error while ACCESS SHARE lock is held")
	}
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != pgCodeLockNotAvailable {
		t.Fatalf("expected SQLSTATE 55P03 (lock_not_available), got: %v", err)
	}
	if retries != 1 {
		t.Fatalf("expected 1 retry log for MaxAttempts=2, got %d", retries)
	}
	if elapsed > 4*time.Second {
		t.Fatalf("lock_timeout should fail fast without piling up locks; took %s", elapsed)
	}

	// Failed migration must NOT be recorded in schema_migrations.
	var recorded bool
	if err := store.Pool().QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = '001_alter_locked.sql')`).Scan(&recorded); err != nil {
		t.Fatalf("check schema_migrations: %v", err)
	}
	if recorded {
		t.Fatal("failed migration must not be recorded in schema_migrations")
	}
}

func TestMigrateLockTimeoutRetriesAndSucceedsOnceLockClears(t *testing.T) {
	store, schema := openIsolatedMigrationDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if _, err := store.Pool().Exec(ctx, "CREATE TABLE retry_target (id TEXT PRIMARY KEY)"); err != nil {
		t.Fatalf("create retry_target: %v", err)
	}

	holderTx, err := store.Pool().Begin(ctx)
	if err != nil {
		t.Fatalf("begin holder tx: %v", err)
	}
	if _, err := holderTx.Exec(ctx, fmt.Sprintf("LOCK TABLE %s.retry_target IN ACCESS SHARE MODE", schema)); err != nil {
		_ = holderTx.Rollback(context.Background())
		t.Fatalf("lock table: %v", err)
	}

	// Release the lock after the first lock_timeout triggers so a subsequent retry succeeds.
	var releaseOnce sync.Once
	releaseLock := func() {
		releaseOnce.Do(func() {
			_ = holderTx.Rollback(context.Background())
		})
	}
	defer releaseLock()

	var mu sync.Mutex
	var retries int
	opts := MigrateOptions{
		LockTimeout:    100 * time.Millisecond,
		MaxAttempts:    5,
		RetryBaseDelay: 40 * time.Millisecond,
		RetryMaxDelay:  120 * time.Millisecond,
		Logf: func(format string, args ...any) {
			mu.Lock()
			retries++
			mu.Unlock()
			releaseLock()
		},
	}

	fsys := fstest.MapFS{
		"m/001_retry_alter.sql": &fstest.MapFile{
			Data: []byte("ALTER TABLE retry_target ADD COLUMN IF NOT EXISTS status TEXT NOT NULL DEFAULT 'ok';"),
		},
	}

	if err := store.migrateFS(ctx, fsys, "m", opts); err != nil {
		t.Fatalf("expected migration to succeed after lock cleared, got: %v", err)
	}
	mu.Lock()
	gotRetries := retries
	mu.Unlock()
	if gotRetries < 1 {
		t.Fatalf("expected at least 1 lock retry before succeeding, got %d", gotRetries)
	}

	if _, err := store.Pool().Exec(ctx, `INSERT INTO retry_target (id, status) VALUES ('r1', 'done')`); err != nil {
		t.Fatalf("expected new column to exist after retry: %v", err)
	}
}

func TestMigrateNonTransactionalConcurrentIndexesAndInvalidRecovery(t *testing.T) {
	store, schema := openIsolatedMigrationDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	fsys := fstest.MapFS{
		"m/001_create_table.sql": &fstest.MapFile{
			Data: []byte(`
				CREATE TABLE items (
					id   TEXT PRIMARY KEY,
					slug TEXT NOT NULL,
					tag  TEXT NOT NULL DEFAULT ''
				);
			`),
		},
		// Explicit directive with TWO concurrent index statements: would fail with SQLSTATE 25001
		// if sent in a single multi-statement simple query or transaction block.
		"m/002_concurrent_directive.sql": &fstest.MapFile{
			Data: []byte(`
				-- +migrate no-transaction
				CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_items_tag ON items (tag);
				CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_items_slug_tag ON items (slug, tag);
			`),
		},
		// No explicit directive: auto-detected via CREATE UNIQUE INDEX CONCURRENTLY.
		"m/003_auto_concurrent.sql": &fstest.MapFile{
			Data: []byte(`
				CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS idx_items_slug_unique ON items (slug);
			`),
		},
	}

	if err := store.migrateFS(ctx, fsys, "m", DefaultMigrateOptions()); err != nil {
		t.Fatalf("migrateFS with concurrent indexes failed: %v", err)
	}
	// Re-running must be idempotent.
	if err := store.migrateFS(ctx, fsys, "m", DefaultMigrateOptions()); err != nil {
		t.Fatalf("second migrateFS failed: %v", err)
	}

	for _, idxName := range []string{"idx_items_tag", "idx_items_slug_tag", "idx_items_slug_unique"} {
		var valid bool
		err := store.Pool().QueryRow(ctx, `
			SELECT i.indisvalid
			FROM pg_class c
			JOIN pg_namespace n ON n.oid = c.relnamespace
			JOIN pg_index i ON i.indexrelid = c.oid
			WHERE n.nspname = $1 AND c.relname = $2
		`, schema, idxName).Scan(&valid)
		if err != nil || !valid {
			t.Fatalf("index %s expected valid=true, got valid=%v err=%v", idxName, valid, err)
		}
	}

	// Verify session-level lock_timeout was reset and did not leak into the pool.
	var lockTimeoutSetting string
	if err := store.Pool().QueryRow(ctx, "SHOW lock_timeout").Scan(&lockTimeoutSetting); err != nil {
		t.Fatalf("SHOW lock_timeout: %v", err)
	}
	if lockTimeoutSetting != "0" {
		t.Fatalf("session lock_timeout leaked into pool: got %q, want \"0\"", lockTimeoutSetting)
	}

	// Invalid concurrent index recovery: insert duplicate values so a raw CREATE UNIQUE INDEX CONCURRENTLY
	// leaves an INVALID index behind, fix the duplicate, and verify migrateFS drops & rebuilds it validly.
	if _, err := store.Pool().Exec(ctx, `INSERT INTO items (id, slug, tag) VALUES ('1', 's1', 'dup'), ('2', 's2', 'dup')`); err != nil {
		t.Fatalf("insert duplicates: %v", err)
	}
	if _, err := store.Pool().Exec(ctx, `CREATE UNIQUE INDEX CONCURRENTLY idx_items_tag_recover ON items (tag)`); err == nil {
		t.Fatal("expected duplicate-key failure to leave an invalid concurrent index")
	}
	var validBefore bool
	if err := store.Pool().QueryRow(ctx, `
		SELECT i.indisvalid
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		JOIN pg_index i ON i.indexrelid = c.oid
		WHERE n.nspname = $1 AND c.relname = 'idx_items_tag_recover'
	`, schema).Scan(&validBefore); err != nil {
		t.Fatalf("expected invalid index stub to exist: %v", err)
	}
	if validBefore {
		t.Fatal("expected idx_items_tag_recover to start invalid")
	}

	if _, err := store.Pool().Exec(ctx, `UPDATE items SET tag = 'unique-2' WHERE id = '2'`); err != nil {
		t.Fatalf("fix duplicate: %v", err)
	}
	fsys["m/004_recover_invalid_idx.sql"] = &fstest.MapFile{
		Data: []byte(`
			-- +migrate no-transaction
			CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS idx_items_tag_recover ON items (tag);
		`),
	}
	if err := store.migrateFS(ctx, fsys, "m", DefaultMigrateOptions()); err != nil {
		t.Fatalf("recover invalid index migration failed: %v", err)
	}
	var validAfter bool
	if err := store.Pool().QueryRow(ctx, `
		SELECT i.indisvalid
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		JOIN pg_index i ON i.indexrelid = c.oid
		WHERE n.nspname = $1 AND c.relname = 'idx_items_tag_recover'
	`, schema).Scan(&validAfter); err != nil || !validAfter {
		t.Fatalf("expected idx_items_tag_recover to be rebuilt valid, got valid=%v err=%v", validAfter, err)
	}
}

func TestMigrateDoesNotRetryNonLockErrors(t *testing.T) {
	store, _ := openIsolatedMigrationDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var retries int
	opts := MigrateOptions{
		LockTimeout:    200 * time.Millisecond,
		MaxAttempts:    5,
		RetryBaseDelay: 200 * time.Millisecond,
		RetryMaxDelay:  1 * time.Second,
		Logf: func(format string, args ...any) {
			retries++
		},
	}
	fsys := fstest.MapFS{
		"m/001_syntax_error.sql": &fstest.MapFile{
			Data: []byte("THIS IS NOT VALID SQL;"),
		},
	}
	err := store.migrateFS(ctx, fsys, "m", opts)
	if err == nil {
		t.Fatal("expected syntax error")
	}
	if retries != 0 {
		t.Fatalf("non-lock error must not retry; got %d retries", retries)
	}
}

func TestMigrateNonTransactionalLockTimeoutRetriesAndSucceeds(t *testing.T) {
	store, schema := openIsolatedMigrationDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if _, err := store.Pool().Exec(ctx, "CREATE TABLE ntx_retry (id TEXT PRIMARY KEY, val TEXT NOT NULL DEFAULT '')"); err != nil {
		t.Fatalf("create ntx_retry: %v", err)
	}

	// ACCESS EXCLUSIVE conflicts with CREATE INDEX CONCURRENTLY's SHARE UPDATE EXCLUSIVE lock.
	holderTx, err := store.Pool().Begin(ctx)
	if err != nil {
		t.Fatalf("begin holder tx: %v", err)
	}
	if _, err := holderTx.Exec(ctx, fmt.Sprintf("LOCK TABLE %s.ntx_retry IN ACCESS EXCLUSIVE MODE", schema)); err != nil {
		_ = holderTx.Rollback(context.Background())
		t.Fatalf("lock table: %v", err)
	}

	var releaseOnce sync.Once
	releaseLock := func() {
		releaseOnce.Do(func() {
			_ = holderTx.Rollback(context.Background())
		})
	}
	defer releaseLock()

	var mu sync.Mutex
	var retries int
	opts := MigrateOptions{
		LockTimeout:    100 * time.Millisecond,
		MaxAttempts:    5,
		RetryBaseDelay: 40 * time.Millisecond,
		RetryMaxDelay:  120 * time.Millisecond,
		Logf: func(format string, args ...any) {
			mu.Lock()
			retries++
			mu.Unlock()
			releaseLock()
		},
	}

	fsys := fstest.MapFS{
		"m/001_ntx_retry_idx.sql": &fstest.MapFile{
			Data: []byte("-- +migrate no-transaction\nCREATE INDEX CONCURRENTLY IF NOT EXISTS idx_ntx_retry_val ON ntx_retry (val);"),
		},
	}

	if err := store.migrateFS(ctx, fsys, "m", opts); err != nil {
		t.Fatalf("expected non-transactional migration to succeed after lock cleared: %v", err)
	}
	mu.Lock()
	gotRetries := retries
	mu.Unlock()
	if gotRetries < 1 {
		t.Fatalf("expected at least 1 lock retry on non-transactional migration, got %d", gotRetries)
	}

	var valid bool
	if err := store.Pool().QueryRow(ctx, `
		SELECT i.indisvalid
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		JOIN pg_index i ON i.indexrelid = c.oid
		WHERE n.nspname = $1 AND c.relname = 'idx_ntx_retry_val'
	`, schema).Scan(&valid); err != nil || !valid {
		t.Fatalf("expected idx_ntx_retry_val valid=true, got valid=%v err=%v", valid, err)
	}

	var lockTimeoutSetting string
	if err := store.Pool().QueryRow(ctx, "SHOW lock_timeout").Scan(&lockTimeoutSetting); err != nil {
		t.Fatalf("SHOW lock_timeout: %v", err)
	}
	if lockTimeoutSetting != "0" {
		t.Fatalf("session lock_timeout leaked into pool: got %q, want \"0\"", lockTimeoutSetting)
	}
}
