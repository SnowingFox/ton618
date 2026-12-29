package db

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/testdb"
)

// Accounts from before the plans: overdraft ends, what is paid in and what is owed stays, and the plans have their new numbers.
// An older server that still drains reads and writes its own columns as before.
func TestMigration144OldAccounts(t *testing.T) {
	ctx := context.Background()
	d, err := Open(ctx, testdb.DSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	ws, err := d.CreateWorkspace(ctx, protocol.Workspace{Name: "Old", Slug: "old-" + uuid.NewString()[:8]})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.pool.Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws.ID) })
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := d.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC()
	exec(`INSERT INTO billing_accounts (workspace_id, plan_id, balance_micros, machine_minutes_used, period_start, period_end, out_of_credits_policy)
		VALUES ($1, 'lite', -2500000, 20000, $2, $3, 'allow_overdraft')
		ON CONFLICT (workspace_id) DO UPDATE SET plan_id = 'lite', balance_micros = -2500000, machine_minutes_used = 20000, out_of_credits_policy = 'allow_overdraft'`, ws.ID, now, now.AddDate(0, 1, 0))
	exec(`UPDATE workspaces SET credits_fallback = 'auto_credits' WHERE id = $1`, ws.ID)
	exec(`UPDATE billing_plans SET included_machine_minutes = 30000, memory_cap_gb = 128 WHERE id = 'lite'`)

	sql, err := os.ReadFile("migrations/144_plans_per_workspace.sql")
	if err != nil {
		t.Fatal(err)
	}
	for range 2 { // it can run again
		exec(string(sql))
	}
	var policy string
	var balance, used, minutes, memory int64
	if err := d.pool.QueryRow(ctx, `SELECT a.out_of_credits_policy, a.balance_micros, a.machine_minutes_used, p.included_machine_minutes, p.memory_cap_gb
		FROM billing_accounts a JOIN billing_plans p ON p.id = a.plan_id WHERE a.workspace_id = $1`, ws.ID).Scan(&policy, &balance, &used, &minutes, &memory); err != nil {
		t.Fatal(err)
	}
	if policy != "block" || balance != -2500000 || used != 20000 || minutes != 12000 || memory != 16 {
		t.Errorf("policy %s, balance %d, used %d of %d minutes, %d GB", policy, balance, used, minutes, memory)
	}
}
