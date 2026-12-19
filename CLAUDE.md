# galaxia project conventions

## UI

- **No layout shift on load.** Any UI whose data loads asynchronously (thread detail, targets, git status, lists, footers, headers) renders a skeleton with the same footprint as the final content while loading. It never renders nothing and then pops in. Use `Skeleton` from `@galaxia/ui`, sized to match the real element (height, rough width, gaps). Switching threads must not move the composer, the footer strip or the header. Example: `TargetFooterSkeleton` in `packages/views/thread/target-footer-popover.tsx`.
- **No jitter from live numbers.** Live durations, token counts and counters use fixed-width slots with tabular digits (`formatDuration`, `DurationRoll`, `NumberRoll`). Durations always include seconds (`1m 0s`, `1h 0m 5s`, `2d 3h 4m 5s`).
- **Stable ordering.** Projects and the branch groups inside them keep a user-defined or creation order. They never reorder because a thread became active.
- **Keep the established look.** Loading states use the pixel `DotGridLoader` and text shimmer, not ring spinners. Before restyling an existing component, compare it with its previous version and keep sizes and motion unless the change was asked for.
- **Optimistic sends.** A message appears in the transcript the moment it is sent. Sending never cancels or interrupts the running turn; while a turn is live, a send is a steer.

## Tests and databases

- **Go tests never touch the live database.** The local server's database (`ton618` on 127.0.0.1:5438, `DATABASE_URL`) holds real data. Go tests read **only** `TON618_TEST_DATABASE_URL` (through `testdb.DSN(t)` in `server/internal/testdb`), skip when it is unset, and fail on the live `ton618` database, `config.DefaultDatabaseURL`, or any database name without `test`. Inside a test binary, `db.Open` and `telemetry.Open` refuse such a URL before connecting. Never read `DATABASE_URL` or fall back to `DefaultDatabaseURL` in a test; `TestNoTestReadsTheLiveDatabaseURL` and the `test-database-guard` workflow fail if you do.
- **Run them with `make test` or `make test-go`.** `scripts/go-test.sh` creates a throwaway `ton618_test_<epoch>_<pid>` database, runs `go test -race` with it, and drops it afterwards. To scope a run: `GO_TEST_ARGS='./internal/db/ -run TestX' make test-go`. To bring your own database, name it `ton618_test_*` and set the variable **inline on the same command line** (each agent tool call is a fresh shell, so an earlier `export` is gone): `TON618_TEST_DATABASE_URL=postgres://ton618:ton618@127.0.0.1:5438/ton618_test_mine?sslmode=disable go test ./internal/db/`.
