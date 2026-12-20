# Database Migrations (`server/internal/db/migrations`)

Migrations are embedded into `ton618-server` and applied in lexicographical filename order by `(*db.DB).Migrate` (`server/internal/db/migrate.go`), serialized across processes via `pg_advisory_lock(618000618)` and tracked in `schema_migrations(version, applied_at)`.

## Production-Safe Checklist

1. **Append-only history.** Never edit, rename, split, or delete an already-applied migration file; `schema_migrations.version` records the exact filename.
2. **Short lock waits (`lock_timeout`).** Every migration attempt runs with `lock_timeout = '5s'` (`SET LOCAL` for transactional migrations; session `SET` + `RESET` for non-transactional migrations, overrideable via `TON618_MIGRATION_LOCK_TIMEOUT`) and bounded exponential-backoff retries on `55P03` (`lock_not_available`) and `40P01` (`deadlock_detected`).
3. **Never combine `ALTER TABLE` with a blocking index build on a live table.**
   - File 1 (`NNN_add_foo_column.sql`): transactional, metadata-only `ALTER TABLE ... ADD COLUMN IF NOT EXISTS` (nullable or constant `DEFAULT`, no volatile defaults or type rewrites).
   - File 2 (`NNN+1_add_foo_index.sql`): non-transactional concurrent index build:
     ```sql
     -- +migrate no-transaction
     CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_threads_foo
         ON threads (foo)
         WHERE foo IS NOT NULL;
     ```
   - `db.Migrate` detects both `-- +migrate no-transaction` and top-level `CREATE [UNIQUE] INDEX CONCURRENTLY` / `DROP INDEX CONCURRENTLY` / `REINDEX ... CONCURRENTLY`, splits statements cleanly, executes each outside a transaction block, and drops any leftover `INVALID` index stub (`NOT indisvalid`) before retrying.
4. **Keep non-transactional migrations idempotent.** Because statements commit individually before `schema_migrations` is updated, every statement in a `-- +migrate no-transaction` file must be safe to re-run (`IF NOT EXISTS`, `IF EXISTS`, `ON CONFLICT`).
5. **Batch heavy data backfills.** Avoid single-statement full-table scans/updates on large tables (`turns`, `threads`, `thread_events`, `automation_runs`, `outcomes`). Add any supporting concurrent index first, then backfill in bounded batches.
6. **Zero-downtime hot reload compatibility (expand/contract).** During `SIGUSR2` hot reload, the draining old server generation keeps serving active turns against the same database while the new binary boots and migrates. Never drop/rename columns or rewrite live state rows in-place in a way that breaks the previous binary.
7. **Startup & reload timeouts.**
   - `TON618_MIGRATION_TIMEOUT` (default `5m`): dedicated migration context decoupled from the 20s `bootCtx`.
   - `TON618_MIGRATION_LOCK_TIMEOUT` (default `5s`): per-attempt PostgreSQL `lock_timeout`.
   - `TON618_RELOAD_READY_TIMEOUT` (default `75s`): hot-reload child readiness wait before aborting handoff.
