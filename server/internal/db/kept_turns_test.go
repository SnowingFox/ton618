package db_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// What a thread used stays in every usage number after the thread is deleted, for the people who saw it before (TON-611).
func TestUsageStaysAfterItsThreadIsDeleted(t *testing.T) {
	d := openTestDB(t)
	ctx := context.Background()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := d.Pool().Exec(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	ws := "kept-" + uuid.NewString()[:8]
	if _, err := d.CreateWorkspace(ctx, protocol.Workspace{ID: ws, Slug: ws, Name: ws}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws) })
	alice, bob := "a-"+ws, "b-"+ws
	for _, u := range []string{alice, bob} {
		exec(`INSERT INTO users (id, workspace_id, email, name) VALUES ($1, $2, $3, $1)`, u, ws, u+"@example.test")
	}
	exec(`INSERT INTO projects (id, workspace_id, target_id, name, cwd) VALUES ($1, $1, $2, 'P', '/tmp')`, ws, db.DefaultLocalTargetID)
	at := time.Date(2026, 11, 3, 10, 0, 0, 0, time.UTC)
	thread := func(id, owner, visibility string, project any, parent any) string {
		t.Helper()
		id += "-" + ws
		exec(`INSERT INTO threads (id, workspace_id, project_id, target_id, created_by_user_id, visibility, route_id, parent_thread_id)
			VALUES ($1, $2, $3, $4, $5, $6, 'thread-route', $7)`, id, ws, project, db.DefaultLocalTargetID, owner, visibility, parent)
		return id
	}
	turn := func(id, thread, user, model, status, code string, used int64) {
		t.Helper()
		id += "-" + ws
		exec(`INSERT INTO turns (id, thread_id, user_id, harness, model_key, status, error_code, created_at) VALUES ($1, $2, NULLIF($3, ''), 'codex', $4, $5, $6, $7)`,
			id, thread, user, model, status, code, at)
		if used > 0 {
			exec(`INSERT INTO turn_usage (id, turn_id, thread_id, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, reasoning_tokens, total_tokens, cost_usd, created_at)
				VALUES ($1, $1, $2, $3, 2, 3, 4, 5, $4, 0.25, $5)`, id, thread, used, used+9, at.Add(time.Minute))
		}
	}
	shared := thread("shared", alice, "workspace", ws, nil)
	side := thread("side", bob, "workspace", ws, shared)
	private := thread("private", bob, "private", nil, nil)
	turn("t1", shared, alice, "m1", "completed", "", 100)
	turn("t2", shared, "", "m2", "failed", "boom", 0) // nobody's: it counts for the thread's owner. It used nothing.
	turn("t3", side, bob, "m2", "completed", "", 50)
	turn("t4", private, bob, "m3", "completed", "", 7)
	exec(`INSERT INTO billing_ledger (workspace_id, entry_type, source, amount_micros, thread_id, model_key, idempotency_key, created_at)
		VALUES ($1, 'model_usage', 'balance', -700, $2, 'm3', $1, $3), ($1, 'sandbox_time', 'balance', -900, $2, '', $1 || 's', $3)`, ws, private, at)

	from, to := at.Add(-time.Hour), at.Add(24*time.Hour)
	numbers := func() map[string]string {
		t.Helper()
		out := map[string]string{}
		add := func(name string, v any, err error) {
			t.Helper()
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			b, _ := json.Marshal(v)
			out[name] = string(b)
		}
		for _, viewer := range []string{"", alice, bob} {
			sum, err := d.UsageSummaryTurns(ctx, ws, viewer, from, to)
			add("summary for "+viewer, sum, err)
			page, err := d.QueryUsageAnalyticsForUser(ctx, ws, viewer, &from, &to, "", 50, time.UTC)
			page.Turns = nil // these lead to their thread
			add("page for "+viewer, page, err)
			admin, err := d.AdminUsageOverview(ctx, db.AdminUsageQuery{WorkspaceID: ws, ViewerUserID: viewer, From: &from, To: to, Location: time.UTC})
			add("overview for "+viewer, admin, err)
		}
		credits, err := d.UsageSummaryCredits(ctx, ws, from, to)
		add("credits", credits, err)
		cloud, err := d.UsageSummaryCloudCredits(ctx, ws, from, to)
		add("cloud credits", cloud, err)
		total, err := d.GetWorkspaceUsageSummary(ctx, ws, &from)
		add("total", total, err)
		return out
	}
	before := numbers()
	if before["summary for "+alice] == before["summary for "+bob] {
		t.Fatal("alice sees the usage of bob's private thread")
	}
	for _, id := range []string{shared, private} { // the side thread goes with its parent
		if err := d.DeleteThread(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	for name, now := range numbers() {
		if now != before[name] {
			t.Errorf("%s changed:\n%s\n%s", name, before[name], now)
		}
	}
	page, err := d.QueryUsageAnalyticsForUser(ctx, ws, "", &from, &to, "", 50, time.UTC)
	if err != nil || len(page.Turns) != 0 {
		t.Errorf("recent turns that lead nowhere: %v, %v", page.Turns, err)
	}
	var kept int
	if err := d.Pool().QueryRow(ctx, `SELECT count(*) FROM kept_turns k JOIN kept_threads t ON t.id = k.thread_id WHERE t.workspace_id = $1`, ws).Scan(&kept); err != nil || kept != 4 {
		t.Errorf("%d turns kept, want 4: %v", kept, err)
	}

	// A whole workspace takes its numbers along.
	exec(`DELETE FROM workspaces WHERE id = $1`, ws)
	if err := d.Pool().QueryRow(ctx, `SELECT count(*) FROM kept_threads WHERE workspace_id = $1`, ws).Scan(&kept); err != nil || kept != 0 {
		t.Errorf("%d threads kept of a deleted workspace: %v", kept, err)
	}
}
