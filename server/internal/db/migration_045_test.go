package db_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
)

// TON-144 migration 045: CLI subscriptions need an explicit Connect from now on. A user who
// already ran a turn on a CLI subscription keeps it (a personal Connect row is recorded); a user
// who never used it starts as found; old opt-out rows for CLI subscriptions are dropped.
func TestMigration045KeepsUsedSubscriptionsConnected(t *testing.T) {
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
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if err := store.SeedLocalDefaults(ctx); err != nil {
		t.Fatalf("SeedLocalDefaults: %v", err)
	}
	pool := store.Pool()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	sfx := fmt.Sprintf("%d", time.Now().UnixNano())
	ws, used, idle := "ws-t144-"+sfx, "usr-t144-used-"+sfx, "usr-t144-idle-"+sfx
	tgt, th, tu := "tgt-t144-"+sfx, "th-t144-"+sfx, "turn-t144-"+sfx
	t.Cleanup(func() {
		c := context.Background()
		_, _ = pool.Exec(c, `DELETE FROM workspaces WHERE id = $1`, ws)
		_, _ = pool.Exec(c, `DELETE FROM users WHERE id IN ($1, $2)`, used, idle)
	})
	exec(`INSERT INTO workspaces (id, name, slug) VALUES ($1, 'T144', $1) ON CONFLICT DO NOTHING`, ws)
	for _, u := range []string{used, idle} {
		exec(`INSERT INTO users (id, workspace_id, email, name) VALUES ($1, $2, $1 || '@t144.test', $1) ON CONFLICT DO NOTHING`, u, ws)
	}
	exec(`INSERT INTO execution_targets (id, workspace_id, node_id, kind, name) VALUES ($3, $1, $2, 'local', 'x') ON CONFLICT DO NOTHING`, ws, db.DefaultLocalNodeID, tgt)
	exec(`INSERT INTO threads (id, workspace_id, target_id, created_by_user_id, title, harness, model_key, route_id)
	      VALUES ($3, $1, $4, $2, 'x', 'codex', 'gpt-6.3-astra', 'subscription:codex')`, ws, used, th, tgt)
	exec(`INSERT INTO turns (id, thread_id, user_id, turn_index, harness, model_key, route_id, status)
	      VALUES ($2, $3, $1, 1, 'codex', 'gpt-6.3-astra', 'subscription:codex', 'completed')`, used, tu, th)
	// An old opt-out row for a CLI subscription: meaningless under the new rule.
	exec(`INSERT INTO provider_configs (id, workspace_id, owner_user_id, scope, name, kind, route_kind, enabled, discovered)
	      VALUES ('discovered:'||$1||':'||$2||':claude', $1, $2, 'personal', 'Claude Code', 'claude', 'subscription', FALSE, TRUE)`, ws, idle)

	// Re-run 045 (Migrate already recorded it on this database before the rows existed).
	sqlBytes, err := os.ReadFile("migrations/045_cli_subscriptions_explicit_connect.sql")
	if err != nil {
		t.Fatal(err)
	}
	exec(string(sqlBytes))

	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM provider_configs WHERE id = 'discovered:'||$1||':'||$2||':codex' AND enabled AND discovered AND scope = 'personal' AND owner_user_id = $2`, ws, used).Scan(&n); err != nil || n != 1 {
		t.Fatalf("used codex subscription connected rows = %d (%v), want 1", n, err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM provider_configs WHERE workspace_id = $1 AND owner_user_id = $2`, ws, idle).Scan(&n); err != nil || n != 0 {
		t.Fatalf("idle user rows = %d (%v), want 0 (found, opt-out dropped)", n, err)
	}
	// Idempotent.
	exec(string(sqlBytes))
}
