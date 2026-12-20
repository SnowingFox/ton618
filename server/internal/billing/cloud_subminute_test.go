package billing_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

func oneUnitWindow(ws, sbx string, end time.Time, secs, micros int64) sandbox.SandboxUsage {
	return sandbox.SandboxUsage{
		WorkspaceID: ws,
		SandboxID:   sbx,
		RequestID:   "req_" + sbx,
		Seconds:     secs,
		VCPU:        1,
		MemoryMB:    4096, // 1 included-minute unit
		Micros:      micros,
		From:        end.Add(-time.Duration(secs) * time.Second),
		To:          end,
	}
}

// TON-306: when included minutes hit 0 after paying 1 full included minute (60 unit-seconds) for
// seconds 1..20 of a sandbox, subsequent sub-minute windows covering seconds 21..60 MUST NOT
// double-charge model credits or balance. Only time beyond the 60 already-paid unit-seconds is
// billed to overage.
func TestSandboxSubMinuteExhaustionNoDoubleCharge(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	ws := newWorkspace(t, store)
	clk := newClock(time.Now().UTC())
	l := newLedger(store, billing.Options{Now: clk.Now})
	cb := billing.NewCloudBilling(l)
	if _, err := l.ChangePlan(ctx, ws, billing.PlanLite, billing.Actor{Kind: "user", ID: "admin"}); err != nil {
		t.Fatalf("ChangePlan: %v", err)
	}
	// Leave exactly 1 included machine minute, 0 included model credits, and 10,000 micros balance.
	exec(t, store, `UPDATE billing_accounts SET machine_minutes_used = 29999, model_micros_used = 20000000 WHERE workspace_id = $1`, ws)
	if _, err := l.TopUp(ctx, ws, 10_000, "test", billing.Actor{Kind: "user", ID: "admin"}, "topup-submin"); err != nil {
		t.Fatalf("TopUp: %v", err)
	}

	base := clk.Now()
	// Window 1 (0..20s): draws the last 1 included minute (60 unit-seconds prepaid). Balance untouched.
	if err := cb.RecordSandboxUsage(ctx, oneUnitWindow(ws, "sbx_sub", base.Add(20*time.Second), 20, 1_000)); err != nil {
		t.Fatalf("window 1: %v", err)
	}
	a := account(t, l, ws)
	if a.MachineMinutesUsed != 30_000 || a.BalanceMicros != 10_000 {
		t.Fatalf("after window 1: minutes=%d balance=%d, want 30000 / 10000", a.MachineMinutesUsed, a.BalanceMicros)
	}

	// Window 2 (20..40s): included minutes left == 0, but 40 prepaid unit-seconds remain -> 0 charge.
	if err := cb.RecordSandboxUsage(ctx, oneUnitWindow(ws, "sbx_sub", base.Add(40*time.Second), 20, 1_000)); err != nil {
		t.Fatalf("window 2: %v", err)
	}
	if a = account(t, l, ws); a.BalanceMicros != 10_000 {
		t.Fatalf("window 2 double-charged balance: got %d, want 10000", a.BalanceMicros)
	}

	// Window 3 (40..60s): 20 prepaid unit-seconds remain -> still 0 charge.
	if err := cb.RecordSandboxUsage(ctx, oneUnitWindow(ws, "sbx_sub", base.Add(60*time.Second), 20, 1_000)); err != nil {
		t.Fatalf("window 3: %v", err)
	}
	if a = account(t, l, ws); a.BalanceMicros != 10_000 {
		t.Fatalf("window 3 double-charged balance: got %d, want 10000", a.BalanceMicros)
	}

	// Window 4 (60..80s): prepaid minute exhausted -> billed full 1,000 micros from balance.
	if err := cb.RecordSandboxUsage(ctx, oneUnitWindow(ws, "sbx_sub", base.Add(80*time.Second), 20, 1_000)); err != nil {
		t.Fatalf("window 4: %v", err)
	}
	if a = account(t, l, ws); a.BalanceMicros != 9_000 {
		t.Fatalf("window 4 balance = %d, want 9000", a.BalanceMicros)
	}
	if got := balanceFromLedger(ledger(t, l, ws)); got != a.BalanceMicros {
		t.Fatalf("ledger balance %d != account %d", got, a.BalanceMicros)
	}
}

// TON-306: a window straddling the end of an already-paid included minute pays overage ONLY for
// the uncovered portion, and a separate sandbox in the same workspace cannot borrow the first
// sandbox's prepaid seconds.
func TestSandboxSubMinuteStraddleAndSandboxIsolation(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	ws := newWorkspace(t, store)
	clk := newClock(time.Now().UTC())
	l := newLedger(store, billing.Options{Now: clk.Now})
	cb := billing.NewCloudBilling(l)
	if _, err := l.ChangePlan(ctx, ws, billing.PlanLite, billing.Actor{Kind: "user", ID: "admin"}); err != nil {
		t.Fatalf("ChangePlan: %v", err)
	}
	exec(t, store, `UPDATE billing_accounts SET machine_minutes_used = 29999, model_micros_used = 20000000 WHERE workspace_id = $1`, ws)
	if _, err := l.TopUp(ctx, ws, 10_000, "test", billing.Actor{Kind: "user", ID: "admin"}, "topup-straddle"); err != nil {
		t.Fatalf("TopUp: %v", err)
	}

	base := clk.Now()
	// sbx_1 uses 20s -> draws 1 included minute (40 prepaid unit-seconds left for sbx_1).
	if err := cb.RecordSandboxUsage(ctx, oneUnitWindow(ws, "sbx_1", base.Add(20*time.Second), 20, 1_000)); err != nil {
		t.Fatalf("sbx_1 window 1: %v", err)
	}

	// sbx_2 runs 20s while left == 0 -> cannot borrow sbx_1's prepaid credit, pays full 1,000.
	if err := cb.RecordSandboxUsage(ctx, oneUnitWindow(ws, "sbx_2", base.Add(20*time.Second), 20, 1_000)); err != nil {
		t.Fatalf("sbx_2 window 1: %v", err)
	}
	if a := account(t, l, ws); a.BalanceMicros != 9_000 {
		t.Fatalf("after sbx_2: balance = %d, want 9000", a.BalanceMicros)
	}

	// sbx_1 runs a 50s window (seconds 20..70, cost 2,500): 40s prepaid, 10s overage -> 2500*10/50 = 500.
	if err := cb.RecordSandboxUsage(ctx, oneUnitWindow(ws, "sbx_1", base.Add(70*time.Second), 50, 2_500)); err != nil {
		t.Fatalf("sbx_1 straddle: %v", err)
	}
	if a := account(t, l, ws); a.BalanceMicros != 8_500 {
		t.Fatalf("after sbx_1 straddle: balance = %d, want 8500", a.BalanceMicros)
	}

	// sbx_1 next 20s window (seconds 70..90, cost 1,000): 0 prepaid left -> full 1,000.
	if err := cb.RecordSandboxUsage(ctx, oneUnitWindow(ws, "sbx_1", base.Add(90*time.Second), 20, 1_000)); err != nil {
		t.Fatalf("sbx_1 post-straddle: %v", err)
	}
	if a := account(t, l, ws); a.BalanceMicros != 7_500 {
		t.Fatalf("after sbx_1 post-straddle: balance = %d, want 7500", a.BalanceMicros)
	}
}

// TON-306: legacy billing_ledger rows written before includedUnitSeconds was recorded still credit
// their remaining prepaid seconds on subsequent sub-minute windows.
func TestSandboxSubMinuteLegacyLedgerBackcompat(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	ws := newWorkspace(t, store)
	clk := newClock(time.Now().UTC())
	l := newLedger(store, billing.Options{Now: clk.Now})
	cb := billing.NewCloudBilling(l)
	if _, err := l.ChangePlan(ctx, ws, billing.PlanLite, billing.Actor{Kind: "user", ID: "admin"}); err != nil {
		t.Fatalf("ChangePlan: %v", err)
	}
	exec(t, store, `UPDATE billing_accounts SET machine_minutes_used = 30000, model_micros_used = 20000000 WHERE workspace_id = $1`, ws)
	if _, err := l.TopUp(ctx, ws, 10_000, "test", billing.Actor{Kind: "user", ID: "admin"}, "topup-legacy"); err != nil {
		t.Fatalf("TopUp: %v", err)
	}

	// Seed a legacy included_minutes row without quantity.includedUnitSeconds (20s used, 1 minute paid).
	legacyQty, _ := json.Marshal(map[string]any{"seconds": 20, "unitSeconds": 20, "costMicros": 1_000, "sandboxId": "sbx_legacy"})
	exec(t, store, `
		INSERT INTO billing_ledger (workspace_id, entry_type, source, amount_micros, machine_minutes, machine_id, idempotency_key, quantity, description, created_at)
		VALUES ($1, 'sandbox_time', 'included_minutes', 0, 1, 'sbx_legacy', $2, $3::jsonb, 'legacy', $4)
	`, ws, "sandbox:sbx_legacy:legacy1", string(legacyQty), clk.Now().UTC())

	// Next 20s window (seconds 20..40) must be covered by the 40 remaining prepaid unit-seconds.
	if err := cb.RecordSandboxUsage(ctx, oneUnitWindow(ws, "sbx_legacy", clk.Now().Add(40*time.Second), 20, 1_000)); err != nil {
		t.Fatalf("legacy follow-up: %v", err)
	}
	if a := account(t, l, ws); a.BalanceMicros != 10_000 {
		t.Fatalf("legacy follow-up charged balance: got %d, want 10000", a.BalanceMicros)
	}
}
