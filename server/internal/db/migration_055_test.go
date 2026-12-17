package db_test

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
)

// TON-192 migration 055 (data only): untouched outcome check prompts (053's wording) are rewritten
// to ask for the same method as the previous readings and the window and sample size; an edited
// prompt stays. Runs in a scratch schema holding just the two tables it touches.
func TestMigration055CheckPromptSameMethod(t *testing.T) {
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
	schema := fmt.Sprintf("t192_%d", time.Now().UnixNano())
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
	exec(`INSERT INTO outcomes (id, code, metric) VALUES ('o1', 'OC-1', 'MR CI push→green p90'), ('o2', 'OC-2', 'Flaky tests')`)
	exec(`INSERT INTO automations (id, outcome_id, instructions) VALUES
		('a1', 'o1', 'Outcome check for OC-1 (MR CI push→green p90): record the reading with ` + "`ton outcomes measure OC-1 <value> --note ''<how>''`" + `, then decide what, if anything, to do next.'),
		('a2', 'o2', 'Measure flaky tests my way')`)

	sqlBytes, err := os.ReadFile("migrations/055_outcome_check_same_method.sql")
	if err != nil {
		t.Fatal(err)
	}
	exec(string(sqlBytes))

	var a1, a2 string
	_ = conn.QueryRow(ctx, `SELECT instructions FROM automations WHERE id = 'a1'`).Scan(&a1)
	_ = conn.QueryRow(ctx, `SELECT instructions FROM automations WHERE id = 'a2'`).Scan(&a2)
	want := "Outcome check for OC-1 (MR CI push→green p90): measure it the same way as the previous readings (same window and statistic) " +
		"and note the window and sample size: `ton outcomes measure OC-1 <value> --note '<how; window; sample size>'`. " +
		"Then decide what, if anything, to do next."
	if a1 != want {
		t.Fatalf("rewritten prompt = %q\nwant %q", a1, want)
	}
	if a2 != "Measure flaky tests my way" {
		t.Fatalf("edited prompt = %q, must stay", a2)
	}
	if strings.Contains(a1, "record the reading with") {
		t.Fatal("old wording left")
	}
	// Idempotent.
	exec(string(sqlBytes))
}
