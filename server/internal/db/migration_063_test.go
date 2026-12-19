package db_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/testdb"
)

// TON-226 migration 063: adds proof/machine/machine_label/models on outcomes, retry_at/retry_count
// on automation_runs, upgrades pending `track` requests and pending initial `budget` requests on
// unapproved outcomes to `approve` with 3 budget tiers, leaves top-up budget requests and decided
// historical requests untouched, and runs idempotently.
func TestMigration063UnifiedApprovalAndAutomationRetry(t *testing.T) {
	dsn := testdb.DSN(t)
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

	schema := fmt.Sprintf("t226_%d", time.Now().UnixNano())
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

	exec(`CREATE TABLE outcomes (
		id TEXT PRIMARY KEY,
		metric TEXT NOT NULL,
		unit TEXT NOT NULL DEFAULT '',
		direction TEXT NOT NULL DEFAULT 'lower',
		goal_kind TEXT NOT NULL DEFAULT 'one_time',
		baseline DOUBLE PRECISION,
		target DOUBLE PRECISION,
		status TEXT NOT NULL DEFAULT 'proposed',
		cadence TEXT NOT NULL DEFAULT '',
		goal TEXT NOT NULL DEFAULT '',
		budget_approved_at TIMESTAMPTZ
	)`)
	exec(`CREATE TABLE outcome_requests (
		id TEXT PRIMARY KEY,
		outcome_id TEXT NOT NULL REFERENCES outcomes(id) ON DELETE CASCADE,
		kind TEXT NOT NULL,
		state TEXT NOT NULL DEFAULT 'pending',
		payload JSONB NOT NULL DEFAULT '{}'::jsonb,
		decided_by_name TEXT NOT NULL DEFAULT '',
		decided_at TIMESTAMPTZ,
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`)
	exec(`CREATE UNIQUE INDEX idx_outcome_requests_one_pending ON outcome_requests (outcome_id, kind) WHERE state = 'pending'`)
	exec(`CREATE TABLE automation_runs (
		id TEXT PRIMARY KEY,
		automation_id TEXT NOT NULL,
		status TEXT NOT NULL DEFAULT 'queued'
	)`)

	// o1: proposed with pending track (suggested $240 + $8/mo)
	// o2: proposed with pending track (no suggested budget -> defaults $15/$45/$120)
	// o3: awaiting_approval with pending initial budget ($80, unapproved)
	// o4: running with pending top-up budget ($50, already approved -> stays budget!)
	// o5: running with historical accepted track -> stays track!
	// o6: awaiting_approval with recurring-only budget ($0 one-time + $20/mo -> must NOT fabricate $45!)
	exec(`INSERT INTO outcomes (id, metric, unit, direction, goal_kind, baseline, target, status, cadence, goal, budget_approved_at) VALUES
		('o1', 'CI p90', 'min', 'lower', 'ongoing', 7.9, 5.0, 'proposed', 'daily', 'Cut CI time', NULL),
		('o2', 'Flaky rate', '%', 'lower', 'one_time', 6.0, 2.0, 'proposed', 'weekly', 'Fix flakes', NULL),
		('o3', 'Untested pkgs', '', 'higher', 'one_time', 42, 48, 'awaiting_approval', 'daily', 'Cover 6 pkgs', NULL),
		('o4', 'Latency p95', 'ms', 'lower', 'ongoing', 300, 150, 'running', 'daily', 'Keep fast', NOW()),
		('o5', 'Old goal', '', 'lower', 'one_time', 10, 2, 'running', 'daily', 'Old', NOW()),
		('o6', 'Error budget', '%', 'lower', 'ongoing', 1.2, 0.5, 'awaiting_approval', 'daily', 'Hold SLO', NULL)`)
	exec(`INSERT INTO outcome_requests (id, outcome_id, kind, state, payload) VALUES
		('r1', 'o1', 'track', 'pending', '{"oneTimeUsd":240,"recurringUsd":8,"recurringPeriod":"monthly"}'),
		('r2', 'o2', 'track', 'pending', '{}'),
		('r3', 'o3', 'budget', 'pending', '{"oneTimeUsd":80,"reason":"Six packages"}'),
		('r4', 'o4', 'budget', 'pending', '{"oneTimeUsd":50,"reason":"Top up"}'),
		('r5', 'o5', 'track', 'accepted', '{"oneTimeUsd":40}'),
		('r6', 'o6', 'budget', 'pending', '{"oneTimeUsd":0,"recurringUsd":20,"recurringPeriod":"monthly"}')`)

	sqlBytes, err := os.ReadFile("migrations/063_outcomes_unified_approval.sql")
	if err != nil {
		t.Fatal(err)
	}
	exec(string(sqlBytes))
	// Idempotent: re-running must succeed and preserve state.
	exec(string(sqlBytes))

	checkReq := func(id, wantKind, wantState string) map[string]any {
		t.Helper()
		var kind, state string
		var raw []byte
		if err := conn.QueryRow(ctx, `SELECT kind, state, payload FROM outcome_requests WHERE id = $1`, id).Scan(&kind, &state, &raw); err != nil {
			t.Fatalf("query %s: %v", id, err)
		}
		if kind != wantKind || state != wantState {
			t.Fatalf("req %s = (%s, %s), want (%s, %s)", id, kind, state, wantKind, wantState)
		}
		var p map[string]any
		if err := json.Unmarshal(raw, &p); err != nil {
			t.Fatalf("unmarshal payload %s: %v", id, err)
		}
		return p
	}

	p1 := checkReq("r1", "approve", "pending")
	tiers1, _ := p1["tiers"].([]any)
	if len(tiers1) != 3 {
		t.Fatalf("r1 tiers = %v, want 3", p1["tiers"])
	}
	mid1 := tiers1[1].(map[string]any)
	if mid1["oneTimeUsd"] != float64(240) || mid1["recurringUsd"] != float64(8) || mid1["suggested"] != true {
		t.Fatalf("r1 suggested tier = %+v", mid1)
	}

	p2 := checkReq("r2", "approve", "pending")
	tiers2 := p2["tiers"].([]any)
	if len(tiers2) != 3 || tiers2[0].(map[string]any)["oneTimeUsd"] != float64(15) || tiers2[1].(map[string]any)["oneTimeUsd"] != float64(45) || tiers2[2].(map[string]any)["oneTimeUsd"] != float64(120) {
		t.Fatalf("r2 default tiers = %v", tiers2)
	}

	p3 := checkReq("r3", "approve", "pending")
	tiers3 := p3["tiers"].([]any)
	if len(tiers3) != 3 || tiers3[1].(map[string]any)["oneTimeUsd"] != float64(80) || p3["summary"] != "Six packages" {
		t.Fatalf("r3 migrated initial budget = %+v", p3)
	}

	// Top-up budget request and historical accepted track must stay untouched.
	checkReq("r4", "budget", "pending")
	checkReq("r5", "track", "accepted")

	// Recurring-only request must keep oneTimeUsd = 0 and scale tiers on recurringUsd.
	p6 := checkReq("r6", "approve", "pending")
	tiers6 := p6["tiers"].([]any)
	if len(tiers6) != 3 || tiers6[0].(map[string]any)["oneTimeUsd"] != float64(0) || tiers6[0].(map[string]any)["recurringUsd"] != float64(10) ||
		tiers6[1].(map[string]any)["oneTimeUsd"] != float64(0) || tiers6[1].(map[string]any)["recurringUsd"] != float64(20) ||
		tiers6[2].(map[string]any)["oneTimeUsd"] != float64(0) || tiers6[2].(map[string]any)["recurringUsd"] != float64(40) {
		t.Fatalf("r6 recurring-only tiers fabricated oneTimeUsd: %+v", tiers6)
	}

	// Columns exist with defaults.
	var proof, machine, machineLabel, models string
	if err := conn.QueryRow(ctx, `SELECT proof, machine, machine_label, models FROM outcomes WHERE id = 'o1'`).Scan(&proof, &machine, &machineLabel, &models); err != nil {
		t.Fatalf("outcomes new cols: %v", err)
	}
	var retryAt *time.Time
	var retryCount int
	exec(`INSERT INTO automation_runs (id, automation_id) VALUES ('run1', 'auto1')`)
	if err := conn.QueryRow(ctx, `SELECT retry_at, retry_count FROM automation_runs WHERE id = 'run1'`).Scan(&retryAt, &retryCount); err != nil || retryAt != nil || retryCount != 0 {
		t.Fatalf("automation_runs retry cols: err=%v retryAt=%v retryCount=%d", err, retryAt, retryCount)
	}
}
