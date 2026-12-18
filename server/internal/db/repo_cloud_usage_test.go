package db_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/testdb"
)

// TestCloudUsageQueries: sandbox_time rows sum once per window (the totals live on one row),
// only created/resumed events in range count a sandbox as started, and thread codes resolve.
func TestCloudUsageQueries(t *testing.T) {
	dsn := testdb.DSN(t)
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
	pool := store.Pool()
	ws := "cloud-usage-" + uuid.NewString()[:8]
	if _, err := store.CreateWorkspace(ctx, protocol.Workspace{ID: ws, Slug: ws, Name: ws}); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws) })
	h := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	ledgerRow := func(key, source string, amount int64, q string, at time.Time) {
		if _, err := pool.Exec(ctx, `INSERT INTO billing_ledger (workspace_id, entry_type, source, amount_micros, quantity, machine_id, idempotency_key, created_at)
			VALUES ($1, 'sandbox_time', $2, $3, $4::jsonb, 'sbx_1', $5, $6)`, ws, source, amount, q, key+ws, at); err != nil {
			t.Fatalf("insert ledger: %v", err)
		}
	}
	// Window 1 (09:10): included row carries the totals, the model-credit row doesn't.
	ledgerRow("w1", "included_minutes", 0, `{"seconds":60,"costMicros":800,"unitSeconds":240}`, h.Add(10*time.Minute))
	ledgerRow("w1#m", "included_model", -400, `{}`, h.Add(10*time.Minute))
	// Window 2 (10:05).
	ledgerRow("w2", "balance", -300, `{"seconds":30,"costMicros":300,"unitSeconds":120}`, h.Add(65*time.Minute))
	// Another entry type never counts.
	if _, err := pool.Exec(ctx, `INSERT INTO billing_ledger (workspace_id, entry_type, source, amount_micros, quantity, idempotency_key, created_at)
		VALUES ($1, 'machine_time', 'balance', -5, '{"seconds":999}'::jsonb, $2, $3)`, ws, "m"+ws, h); err != nil {
		t.Fatalf("insert machine_time: %v", err)
	}

	rows, err := store.CloudUsageRows(ctx, ws, h, h.Add(3*time.Hour))
	if err != nil {
		t.Fatalf("CloudUsageRows: %v", err)
	}
	if len(rows) != 2 || rows[0].Seconds != 60 || rows[0].Micros != 800 || !rows[0].Hour.Equal(h) ||
		rows[1].Seconds != 30 || !rows[1].Hour.Equal(h.Add(time.Hour)) {
		t.Fatalf("rows: %+v", rows)
	}
	credits, err := store.UsageSummaryCloudCredits(ctx, ws, h, h.Add(3*time.Hour))
	if err != nil {
		t.Fatalf("UsageSummaryCloudCredits: %v", err)
	}
	var billed int64
	for _, c := range credits {
		if c.EntryType != "sandbox_time" {
			t.Fatalf("credit row type %q", c.EntryType)
		}
		billed += c.Micros
	}
	if billed != 700 {
		t.Fatalf("billed = %d, want 700 (included minutes are free)", billed)
	}

	// Started: one created in range, one resumed in range, one only before the range.
	sbx := func(id string, evType string, at time.Time) {
		if _, err := pool.Exec(ctx, `INSERT INTO cloud_sandboxes (id, request_id, workspace_id, state, requested_at)
			VALUES ($1, $2, $3, 'running', $4) ON CONFLICT (id) DO NOTHING`, id+ws, "req_"+id+ws, ws, h.Add(-24*time.Hour)); err != nil {
			t.Fatalf("insert sandbox: %v", err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO cloud_sandbox_events (sandbox_id, workspace_id, type, at) VALUES ($1, $2, $3, $4)`,
			id+ws, ws, evType, at); err != nil {
			t.Fatalf("insert event: %v", err)
		}
	}
	sbx("a", "created", h.Add(time.Minute))
	sbx("b", "created", h.Add(-2*time.Hour))
	sbx("b", "resumed", h.Add(2*time.Minute))
	sbx("c", "created", h.Add(-2*time.Hour))
	sbx("c", "paused", h.Add(3*time.Minute))
	n, err := store.CountCloudSandboxesStarted(ctx, ws, h, h.Add(time.Hour))
	if err != nil || n != 2 {
		t.Fatalf("started = %d (%v), want 2", n, err)
	}

	if code, err := store.ThreadCodeByID(ctx, "no-such-thread"); err != nil || code != "" {
		t.Fatalf("missing thread code = %q, %v", code, err)
	}
}
