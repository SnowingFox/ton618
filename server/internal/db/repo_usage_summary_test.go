package db_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TestUsageSummaryRowsPostgresIntegration checks the usage summary queries: hour grouping,
// route/model/member attribution, the private-work flag and which ledger rows count as credits.
// It only runs against a throwaway *_test_* database.
func TestUsageSummaryRowsPostgresIntegration(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("TON618_TEST_DATABASE_URL"))
	if dsn == "" || !strings.Contains(dsn, "_test_") {
		t.Skip("TON618_TEST_DATABASE_URL (a *_test_* database) not set; skipping Postgres integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	store, err := db.Open(ctx, dsn)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(store.Close)
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if err := store.SeedLocalDefaults(ctx); err != nil {
		t.Fatalf("SeedLocalDefaults: %v", err)
	}
	pool := store.Pool()
	ws := "usage-sum-" + uuid.NewString()[:8]
	if _, err := store.CreateWorkspace(ctx, protocol.Workspace{ID: ws, Slug: ws, Name: ws}); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws) })
	alice, bob := "u-a-"+ws, "u-b-"+ws
	for _, u := range []struct{ id, name string }{{alice, "Alice"}, {bob, "Bob"}} {
		if _, err := pool.Exec(ctx, `INSERT INTO users (id, workspace_id, email, name) VALUES ($1, $2, $3, $4)`,
			u.id, ws, u.id+"@example.test", u.name); err != nil {
			t.Fatalf("insert user: %v", err)
		}
	}
	proj := "p-" + ws
	if _, err := pool.Exec(ctx, `INSERT INTO projects (id, workspace_id, target_id, name, cwd) VALUES ($1, $2, $3, 'P', '/tmp')`, proj, ws, db.DefaultLocalTargetID); err != nil {
		t.Fatalf("insert project: %v", err)
	}
	thread := func(id, owner string, project *string, visibility string) {
		if _, err := pool.Exec(ctx, `INSERT INTO threads (id, workspace_id, project_id, target_id, created_by_user_id, visibility)
			VALUES ($1, $2, $3, $4, $5, $6)`, id, ws, project, db.DefaultLocalTargetID, owner, visibility); err != nil {
			t.Fatalf("insert thread: %v", err)
		}
	}
	thProject, thScratch, thBobPrivate := "th1-"+ws, "th2-"+ws, "th3-"+ws
	thread(thProject, alice, &proj, "workspace")
	thread(thScratch, alice, nil, "workspace")
	thread(thBobPrivate, bob, &proj, "private")

	base := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	n := 0
	turn := func(threadID, userID, route, model string, at time.Time, in, out, cr, cw int64) {
		n++
		turnID := "tu-" + ws + "-" + string(rune('a'+n))
		if _, err := pool.Exec(ctx, `INSERT INTO turns (id, thread_id, user_id, route_id, model_key) VALUES ($1, $2, NULLIF($3, ''), $4, $5)`,
			turnID, threadID, userID, route, model); err != nil {
			t.Fatalf("insert turn: %v", err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO turn_usage (id, turn_id, thread_id, model_key, input_tokens, output_tokens,
			cache_read_tokens, cache_write_tokens, total_tokens, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 0, $9)`,
			"u"+turnID, turnID, threadID, model, in, out, cr, cw, at); err != nil {
			t.Fatalf("insert turn usage: %v", err)
		}
	}
	turn(thProject, alice, "magpie", "claude-2/claude-opus-5-5", base.Add(5*time.Minute), 10, 20, 300, 4)
	turn(thProject, alice, "magpie", "claude-2/claude-opus-5-5", base.Add(50*time.Minute), 1, 2, 3, 4)
	turn(thScratch, "", "official", "official/anthropic/claude-sonnet-5-5", base.Add(2*time.Hour), 100, 10, 0, 0)
	turn(thBobPrivate, bob, "subscription", "claude-opus-5-5", base.Add(3*time.Hour), 7, 7, 0, 0)
	turn(thProject, alice, "magpie", "x", base.Add(48*time.Hour), 999, 0, 0, 0) // out of range

	ledger := func(entryType, source, threadID, userID, model string, amount int64, at time.Time) {
		n++
		if _, err := pool.Exec(ctx, `INSERT INTO billing_ledger (workspace_id, entry_type, source, amount_micros, thread_id, user_id,
			model_key, idempotency_key, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
			ws, entryType, source, amount, threadID, userID, model, ws+"-"+string(rune('a'+n)), at); err != nil {
			t.Fatalf("insert ledger: %v", err)
		}
	}
	ledger("model_usage", "included_model", thScratch, "", "official/anthropic/claude-sonnet-5-5", -1500, base.Add(2*time.Hour))
	ledger("model_usage", "balance", thScratch, alice, "official/anthropic/claude-sonnet-5-5", -500, base.Add(2*time.Hour+time.Minute))
	ledger("machine_time", "included_model", "", "", "", -3332, base.Add(4*time.Hour))
	ledger("machine_time", "included_minutes", thProject, alice, "", 0, base.Add(4*time.Hour)) // minutes, no credits
	ledger("model_usage", "external", thProject, alice, "claude-2/claude-opus-5-5", 0, base)   // own key
	ledger("topup", "balance", "", "", "", 20_000_000, base)                                   // not usage

	from, to := base, base.Add(24*time.Hour)

	// Workspace-wide (no viewer): every thread.
	rows, err := store.UsageSummaryTurns(ctx, ws, "", from, to)
	if err != nil {
		t.Fatalf("UsageSummaryTurns: %v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("want 3 groups (two magpie turns share an hour), got %d: %+v", len(rows), rows)
	}
	r0 := rows[0]
	if !r0.Hour.Equal(base) || r0.ModelKey != "claude-2/claude-opus-5-5" || r0.RouteID != "magpie" || r0.UserID != alice ||
		r0.UserName != "Alice" || r0.Private || r0.InputTokens != 11 || r0.CacheReadTokens != 303 || r0.TotalTokens != 344 {
		t.Fatalf("magpie hour: %+v", r0)
	}
	r1 := rows[1]
	// No turn user: falls back to the thread creator. No project: private work.
	if r1.RouteID != "official" || r1.UserID != alice || !r1.Private || r1.TotalTokens != 110 {
		t.Fatalf("official scratch: %+v", r1)
	}
	if r2 := rows[2]; r2.UserID != bob || r2.UserName != "Bob" || !r2.Private || r2.RouteID != "subscription" {
		t.Fatalf("bob private: %+v", r2)
	}

	// Alice viewing: Bob's private thread is hidden.
	rows, err = store.UsageSummaryTurns(ctx, ws, alice, from, to)
	if err != nil || len(rows) != 2 {
		t.Fatalf("viewer scope: %v %+v", err, rows)
	}

	credits, err := store.UsageSummaryCredits(ctx, ws, from, to)
	if err != nil {
		t.Fatalf("UsageSummaryCredits: %v", err)
	}
	var model, machine int64
	for _, c := range credits {
		switch c.EntryType {
		case "model_usage":
			model += c.Micros
			if c.UserID != alice || !c.Private || c.UserName != "Alice" {
				t.Fatalf("model credit attribution: %+v", c)
			}
		case "machine_time":
			machine += c.Micros
			if c.UserID != "" || c.Private {
				t.Fatalf("machine credit with no thread: %+v", c)
			}
		}
	}
	if model != 2000 || machine != 3332 {
		t.Fatalf("credits: model %d machine %d (%+v)", model, machine, credits)
	}
}
