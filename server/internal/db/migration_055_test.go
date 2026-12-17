package db_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
)

// TON-192 migration 055: existing outcomes get definition v1 derived from the title/metric/unit
// (a title like "… p90（14 天滚动）" → p90 over a rolling 14-day window), a version row,
// and readings that recorded no window stay "unknown" (on the chart, "window not recorded").
// Untouched TON-179 check prompts are rewritten; edited ones stay. Runs in a scratch schema.
func TestMigration055DerivesDefinitions(t *testing.T) {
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
	exec(`CREATE TABLE outcomes (id TEXT PRIMARY KEY, code TEXT NOT NULL, title TEXT NOT NULL, metric TEXT NOT NULL,
		unit TEXT NOT NULL DEFAULT '', baseline DOUBLE PRECISION, approved_at TIMESTAMPTZ, approved_by_name TEXT NOT NULL DEFAULT '',
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW())`)
	exec(`CREATE TABLE outcome_measurements (id TEXT PRIMARY KEY, outcome_id TEXT NOT NULL REFERENCES outcomes(id), value DOUBLE PRECISION NOT NULL)`)
	exec(`CREATE TABLE automations (id TEXT PRIMARY KEY, outcome_id TEXT, instructions TEXT NOT NULL DEFAULT '',
		updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW())`)
	exec(`INSERT INTO outcomes (id, code, title, metric, unit, baseline, approved_by_name) VALUES
		('o1', 'OC-1', 'web-app MR CI push→绿灯 p90（14 天滚动）', 'web-app MR CI push→绿灯 p90（14 天滚动）', 's', 366, 'Owner'),
		('o2', 'OC-2', 'Flaky test rate', 'Flaky rate', '%', NULL, ''),
		('o3', 'OC-3', 'Open bugs', 'Open bugs', 'bugs', NULL, ''),
		('o4', 'OC-4', 'Weekly deploys', 'Deploys per week', 'count', NULL, ''),
		('o5', 'OC-5', 'Zero incidents in 10000000000 days', 'Incidents', 'count', NULL, '')`)
	exec(`INSERT INTO outcome_measurements (id, outcome_id, value) VALUES ('m1', 'o1', 366), ('m2', 'o1', 302)`)
	exec(`INSERT INTO automations (id, outcome_id, instructions) VALUES
		('a1', 'o3', 'Outcome check for OC-3 (Open bugs): record the reading with ` + "`ton outcomes measure OC-3 <value> --note ''<how>''`" + `, then decide what, if anything, to do next.'),
		('a2', 'o2', 'Measure flaky tests my way')`)

	sqlBytes, err := os.ReadFile("migrations/055_outcome_definitions.sql")
	if err != nil {
		t.Fatal(err)
	}
	exec(string(sqlBytes))

	def := func(id string) map[string]any {
		t.Helper()
		var raw []byte
		var v int
		if err := conn.QueryRow(ctx, `SELECT definition, definition_version FROM outcomes WHERE id = $1`, id).Scan(&raw, &v); err != nil {
			t.Fatal(err)
		}
		if v != 1 {
			t.Fatalf("%s version = %d", id, v)
		}
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		return m
	}
	oc1 := def("o1")
	w, _ := oc1["window"].(map[string]any)
	if oc1["statistic"] != "p90" || w["kind"] != "rolling" || w["days"] != float64(14) || oc1["derived"] != true {
		t.Fatalf("OC-1 derived = %+v", oc1)
	}
	if d := def("o2"); d["statistic"] != "rate" {
		t.Fatalf("OC-2 = %+v", d)
	}
	if d := def("o3"); d["statistic"] != "value" || d["window"].(map[string]any)["kind"] != "point" {
		t.Fatalf("OC-3 = %+v", d)
	}
	if d := def("o4"); d["window"].(map[string]any)["period"] != "week" {
		t.Fatalf("OC-4 = %+v", d)
	}
	var rows int
	var baseline *float64
	var by string
	if err := conn.QueryRow(ctx, `SELECT COUNT(*) FROM outcome_definitions`).Scan(&rows); err != nil || rows != 5 {
		t.Fatalf("version rows = %d (%v)", rows, err)
	}
	// A huge day count doesn't overflow the cast (no rolling window from it).
	if d := def("o5"); d["window"].(map[string]any)["kind"] == "rolling" {
		t.Fatalf("OC-5 = %+v", d)
	}
	if err := conn.QueryRow(ctx, `SELECT baseline, approved_by_name FROM outcome_definitions WHERE outcome_id = 'o1'`).Scan(&baseline, &by); err != nil ||
		baseline == nil || *baseline != 366 || by != "Owner" {
		t.Fatalf("OC-1 v1 = %v %q (%v)", baseline, by, err)
	}
	var conf string
	var version int
	if err := conn.QueryRow(ctx, `SELECT string_agg(DISTINCT conformance, ','), MAX(definition_version) FROM outcome_measurements`).Scan(&conf, &version); err != nil ||
		conf != "unknown" || version != 1 {
		t.Fatalf("old readings = %q v%d (%v)", conf, version, err)
	}
	var a1, a2 string
	_ = conn.QueryRow(ctx, `SELECT instructions FROM automations WHERE id = 'a1'`).Scan(&a1)
	_ = conn.QueryRow(ctx, `SELECT instructions FROM automations WHERE id = 'a2'`).Scan(&a2)
	if !strings.Contains(a1, "measure exactly as the outcome's definition says") || !strings.Contains(a1, "ton outcomes measure OC-3 <value> --window-start") {
		t.Fatalf("rewritten prompt = %q", a1)
	}
	if a2 != "Measure flaky tests my way" {
		t.Fatalf("edited prompt = %q, must stay", a2)
	}
	// Idempotent.
	exec(string(sqlBytes))
	if err := conn.QueryRow(ctx, `SELECT COUNT(*) FROM outcome_definitions`).Scan(&rows); err != nil || rows != 5 {
		t.Fatalf("version rows after a rerun = %d (%v)", rows, err)
	}
}
