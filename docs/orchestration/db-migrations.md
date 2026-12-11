# db-migrations

## What it owns

The PostgreSQL schema for ton618 and the forward-only migration runner that applies it at startup.
It defines the workspace, user, node, target, project, thread, turn and event tables, plus the
additive patches that have evolved them, and guarantees every process converges on the same schema
before serving traffic. It owns no runtime logic beyond opening the pool and recording applied versions.

## Entry points

- `server/internal/db/db.go:29` — `Open` parses the DSN, sizes the pgx pool (default 16 conns), and pings before returning.
- `server/internal/db/db.go:73` — `Migrate` reads the embedded `migrations/*.sql` FS and applies every pending file.
- `server/internal/db/db.go:69` — `migrationLockID` (`618000618`) is the advisory lock that serializes runners across processes.
- `server/internal/db/db.go:89` — creates `schema_migrations(version, applied_at)` if absent; the only bookkeeping table.
- `server/internal/db/migrations/001_initial.sql:3` — base schema: workspaces, users, nodes, execution_targets, projects, threads.
- `server/internal/db/migrations/001_initial.sql:117` — turns, thread_events (`:154`), turn_usage (`:166`): the transcript/rewind substrate.
- `server/internal/db/repo_threads.go:32` — `CreateThread` is the canonical insert; its column list mirrors every later column addition.
- `server/internal/db/repo_threads.go:332` — `UpdateThreadTitleAuto` is the main consumer of the `title_source` invariant.

## Invariants

- Migrations are forward-only and immutable: a file is identified by its exact name in
  `schema_migrations`, so editing an already-applied file changes nothing anywhere (`db.go:113`).
- Ordering is lexicographic over filenames, so numeric prefixes must stay zero-padded (`db.go:109`).
- Each file applies in one transaction together with its `schema_migrations` insert; a failure
  rolls back both (`db.go:126`–`db.go:139`).
- `title_source` is one of `default` | `auto` | `user`, and only non-`user` rows may be renamed by
  auto-titling (`005_title_source_and_checkpoints.sql:5`, `repo_threads.go:332`).
- Every thread row carries a workspace and target; project and creating user are optional
  (`001_initial.sql:84`).

## Sharp edges

- Statements that cannot run inside a transaction — `CREATE INDEX CONCURRENTLY`, some
  `ALTER TYPE ... ADD VALUE` — abort the whole file because the runner wraps it in a tx (`db.go:126`).
- A migration numbered below an already-applied one silently never runs; the runner compares exact
  filenames, not numeric order (`db.go:113`).
- Non-`IF NOT EXISTS` DDL fails against a partially migrated database; later files always use
  `ADD COLUMN IF NOT EXISTS` (`003_captains_and_permissions.sql:3`, `005_title_source_and_checkpoints.sql:5`).
- Backfills such as the title fixup (`005_title_source_and_checkpoints.sql:9`) run once only; if the
  app's notion of a default placeholder changes, old rows keep the stale classification.
- Empty string is the SQL "missing" convention but `nullableString` turns it into `NULL`
  (`db.go:154`), so new columns must be nullable or defaulted consistently with `repo_threads.go:32`.
