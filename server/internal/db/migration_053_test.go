package db_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
)

// TON-179 migration 053: outcomes that existed before the goal kind keep behaving as they did
// (ongoing: they stay in monitoring at the target); new ones default to one_time. Old check
// prompts are rewritten to the neutral one; edited prompts stay. Runs the SQL in a scratch schema
// holding just the two tables it touches, so the shared test database is never altered.
func TestMigration053GoalKindBackfillAndCheckPrompt(t *testing.T) {
	dsn := os.Getenv("TON618_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TON618_TEST_DATABASE_URL not set (never runs on the live database)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	store, err := db.Open(ctx, dsn)
	if err != nil {
		t.Skipf("postgres unreachable: %v", err)
	}
	defer store.Close()
	conn, err := store.Pool().Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	schema := fmt.Sprintf("t179_%d", time.Now().UnixNano())
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	exec(`CREATE SCHEMA ` + schema)
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DROP SCHEMA `+schema+` CASCADE`)
	})
	exec(`SET search_path TO ` + schema)
	defer func() { _, _ = conn.Exec(context.Background(), `RESET search_path`) }()
	exec(`CREATE TABLE outcomes (id TEXT PRIMARY KEY, code TEXT NOT NULL, metric TEXT NOT NULL)`)
	exec(`CREATE TABLE automations (id TEXT PRIMARY KEY, outcome_id TEXT, instructions TEXT NOT NULL DEFAULT '',
		updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW())`)
	exec(`INSERT INTO outcomes (id, code, metric) VALUES ('o1', 'OC-1', 'PR required-CI p90'), ('o2', 'OC-2', 'Flaky tests')`)
	exec(`INSERT INTO automations (id, outcome_id, instructions) VALUES
		('a1', 'o1', 'Outcome check for OC-1 (PR required-CI p90): measure it and record the value with ` +
		"`ton outcomes measure OC-1 <value> --note ''<how>''`" + `. If the target is met, say so; if the plan needs to change, propose it.'),
		('a2', 'o2', 'Measure flaky tests my way')`)

	sqlBytes, err := os.ReadFile("migrations/053_outcome_goal_kind.sql")
	if err != nil {
		t.Fatal(err)
	}
	exec(string(sqlBytes))

	var kinds string
	if err := conn.QueryRow(ctx, `SELECT string_agg(goal_kind, ',' ORDER BY id) FROM outcomes`).Scan(&kinds); err != nil || kinds != "ongoing,ongoing" {
		t.Fatalf("existing kinds = %q (%v), want ongoing,ongoing", kinds, err)
	}
	exec(`INSERT INTO outcomes (id, code, metric) VALUES ('o3', 'OC-3', 'Open bugs')`)
	var fresh string
	if err := conn.QueryRow(ctx, `SELECT goal_kind FROM outcomes WHERE id = 'o3'`).Scan(&fresh); err != nil || fresh != "one_time" {
		t.Fatalf("new outcome kind = %q (%v), want one_time", fresh, err)
	}
	var a1, a2 string
	if err := conn.QueryRow(ctx, `SELECT instructions FROM automations WHERE id = 'a1'`).Scan(&a1); err != nil {
		t.Fatal(err)
	}
	if want := "Outcome check for OC-1 (PR required-CI p90): record the reading with `ton outcomes measure OC-1 <value> --note '<how>'`, then decide what, if anything, to do next."; a1 != want {
		t.Fatalf("rewritten prompt = %q\nwant %q", a1, want)
	}
	if err := conn.QueryRow(ctx, `SELECT instructions FROM automations WHERE id = 'a2'`).Scan(&a2); err != nil || a2 != "Measure flaky tests my way" {
		t.Fatalf("edited prompt = %q (%v), must stay", a2, err)
	}
	// Idempotent.
	exec(string(sqlBytes))
}
