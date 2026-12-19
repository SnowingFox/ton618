# Agent notes

Read [CLAUDE.md](CLAUDE.md) first; it holds the project conventions for every agent (Claude, Codex, others).

## Go tests and the live database

The local server's database (`ton618` on 127.0.0.1:5438) is the owner's live data. Go tests read only `TON618_TEST_DATABASE_URL`, skip without it, and refuse the live `ton618` database, `config.DefaultDatabaseURL`, and any database name without `test`.

- Run `make test-go` (or `make test`): it creates a throwaway `ton618_test_*` database, runs the suite, and drops it. Scope with `GO_TEST_ARGS='./internal/db/ -run TestX' make test-go`.
- Bringing your own database: name it `ton618_test_*` and set `TON618_TEST_DATABASE_URL=…` inline on the same command line as `go test`. Never rely on an earlier `export`.
- New test helpers get their DSN from `testdb.DSN(t)` (`server/internal/testdb`). Never read `DATABASE_URL` in a test.

## Code size and module naming

Source files (`.go`, `.ts`, `.tsx`, `.mjs`, `.css`) have a **600-line** non-blank, non-comment budget (**1000** for tests), enforced by `bun run check` (`make check`) and the `file-size-ratchet` CI workflow.

- Existing oversized files are grandfathered in `config/file-size-baseline.txt` and may **never grow**; the baseline may only shrink (`bun run check:file-size -- --update --write`).
- Split oversized files along responsibilities instead of bypassing the check. Name new files after the concrete domain concept — never `helpers`, `utils`, `common`, or `misc`. See [CLAUDE.md](CLAUDE.md) for the full conventions.
