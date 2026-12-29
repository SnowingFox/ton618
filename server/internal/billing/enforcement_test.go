package billing_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/config"
)

// TestSelfHostedServerNeverOutOfCredits is TON-92 A: a local or self-hosted server (billing
// not enforced) on a free plan with zero credits. Nobody is ever "out of credits", Official
// calls and cloud machines are admitted, and usage is still metered.
func TestSelfHostedServerNeverOutOfCredits(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	ws := newWorkspace(t, store)
	l := newLedger(store, billing.Options{NotEnforced: true})

	a := account(t, l, ws)
	if a.PlanID != billing.PlanFree || a.BalanceMicros != 0 || a.ModelMicrosIncluded != 0 {
		t.Fatalf("want a free workspace with zero credits, got %+v", a)
	}
	if a.OutOfCredits || a.BillingEnforced {
		t.Fatalf("self-hosted account: outOfCredits=%v billingEnforced=%v, want both false", a.OutOfCredits, a.BillingEnforced)
	}
	if adm := l.AdmitModel(ctx, ws, "", ""); !adm.Allowed {
		t.Fatalf("AdmitModel on a self-hosted server: %+v", adm)
	}
	if adm := l.AdmitMachine(ctx, ws, "large", 0); !adm.Allowed {
		t.Fatalf("AdmitMachine on a self-hosted server: %+v", adm)
	}
	h, adm := l.ReserveModel(ctx, ws, "u1", "", "req-self", 10_000, 0)
	if !adm.Allowed || h.Micros != 10_000 {
		t.Fatalf("ReserveModel on a self-hosted server: %+v %+v", h, adm)
	}
	if got, err := l.ExtendModelReservation(ctx, ws, "req-self", 25_000); err != nil || got != 25_000 {
		t.Fatalf("ExtendModelReservation: %d %v", got, err)
	}

	// Usage is still recorded (Usage page), but the balance never goes negative and the
	// account still isn't out of credits afterwards.
	if err := l.RecordModelUsage(ctx, billing.ModelUsage{WorkspaceID: ws, ModelKey: "m", CostMicros: 40_000, IdempotencyKey: "self-billed"}); err != nil {
		t.Fatal(err)
	}
	if entries := ledger(t, l, ws); len(entries) == 0 {
		t.Fatal("self-hosted usage was not metered")
	}
	if a := account(t, l, ws); a.OutOfCredits || a.BalanceMicros < 0 {
		t.Fatalf("after usage: %+v", a)
	}
}

// TestSubscriptionTurnWithZeroCredits: a user's own subscription or key is never gated or
// charged, even on a hosted server whose workspace has nothing left.
func TestSubscriptionTurnWithZeroCredits(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	ws := newWorkspace(t, store)
	l := newLedger(store, billing.Options{}) // hosted: enforced

	if a := account(t, l, ws); !a.OutOfCredits || !a.BillingEnforced {
		t.Fatalf("want a hosted workspace that is out of credits, got %+v", a)
	}
	// A subscription turn's usage is recorded at $0 and changes nothing.
	if err := l.RecordModelUsage(ctx, billing.ModelUsage{WorkspaceID: ws, ModelKey: "claude-sonnet-5-5", InputTokens: 5000, OutputTokens: 800,
		CostMicros: 120_000, BYOK: true, ThreadID: "th-sub", TurnID: "turn-sub", IdempotencyKey: "sub-1"}); err != nil {
		t.Fatal(err)
	}
	a := account(t, l, ws)
	if a.BalanceMicros != 0 || a.ModelMicrosUsed != 0 {
		t.Fatalf("a subscription turn touched credits: %+v", a)
	}
	entries := ledger(t, l, ws)
	if len(entries) != 1 || entries[0].Source != billing.SourceExternal || entries[0].AmountMicros != 0 {
		t.Fatalf("subscription usage ledger: %+v", entries)
	}
	if v, _ := entries[0].Quantity["outOfCredits"].(bool); v {
		t.Fatalf("subscription usage flagged out of credits: %+v", entries[0].Quantity)
	}
}

// TestHostedOfficialTurnWithZeroCredits: on hosted ton618, an Official model call from a
// workspace with zero credits is refused (out_of_credits) and never charged.
func TestHostedOfficialTurnWithZeroCredits(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	ws := newWorkspace(t, store)
	l := newLedger(store, billing.Options{})

	if adm := l.AdmitModel(ctx, ws, "", ""); adm.Allowed || adm.Code != billing.CodeOutOfCredits {
		t.Fatalf("AdmitModel with zero credits: %+v", adm)
	}
	if _, adm := l.ReserveModel(ctx, ws, "u1", "", "req-official", 10_000, 0); adm.Allowed || adm.Code != billing.CodeOutOfCredits {
		t.Fatalf("ReserveModel with zero credits: %+v", adm)
	}
	if adm := l.AdmitMachine(ctx, ws, "small", 0); adm.Allowed {
		t.Fatalf("AdmitMachine on a free plan with zero credits: %+v", adm)
	}
	if entries := ledger(t, l, ws); len(entries) != 0 {
		t.Fatalf("a refused Official call wrote the ledger: %+v", entries)
	}
}

// TestBillingEnforcedDefaults: only a hosted ton618 (jwt with Stripe or ton618's Official
// gateway) enforces credits by default; local-mode and other self-hosted servers don't, and
// TON618_BILLING overrides either way.
func TestBillingEnforcedDefaults(t *testing.T) {
	for _, tc := range []struct {
		raw, mode string
		hosted    bool
		want      bool
	}{
		{"", "local", false, false},
		{"", "local", true, false}, // local mode is always someone's own install
		{"", "jwt", true, true},    // ton618.ai: Official gateway / Stripe
		{"", "jwt", false, false},  // a friend's self-hosted multi-user server
		{"on", "local", false, true},
		{"off", "jwt", true, false},
		{"false", "jwt", true, false},
		{"1", "local", false, true},
		{"bogus", "jwt", true, true},
		{"bogus", "local", true, false},
	} {
		if got := config.ResolveBillingEnforced(tc.raw, tc.mode, tc.hosted); got != tc.want {
			t.Errorf("ResolveBillingEnforced(%q, %q, hosted=%v) = %v, want %v", tc.raw, tc.mode, tc.hosted, got, tc.want)
		}
	}
}

// Without limits (TON-630) the account says all that was used, whoever pays for it, and that nothing is included. The same use on
// a server that bills stays counted against the plan.
func TestAccountWithoutLimitsSaysWhatWasUsed(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	for _, plan := range []string{billing.PlanFree, billing.PlanLite} {
		ws := newWorkspace(t, store)
		l := newLedger(store, billing.Options{NotEnforced: true, DefaultPlan: plan})
		if a := account(t, l, ws); a.MachineMinutesUsed != 0 || a.ModelMicrosUsed != 0 || a.MachineMinutesIncluded != 0 || a.ModelMicrosIncluded != 0 {
			t.Fatalf("%s, before any use: %+v", plan, a)
		}
		if any, err := l.AnythingRecorded(ctx, ws); err != nil || any {
			t.Fatalf("%s, before any use: recorded=%v, %v", plan, any, err)
		}
		if err := l.RecordMachineUsage(ctx, machineUsage(ws, "without-limits-"+ws, 3)); err != nil {
			t.Fatal(err)
		}
		// 4 vCPU for 30 seconds is 2 minutes. The second window crosses from one payer to the next in a paid plan.
		for i, sbx := range []string{"sbx_a" + ws, "sbx_b" + ws} {
			if err := billing.NewCloudBilling(l).RecordSandboxUsage(ctx, sandboxWindow(ws, sbx, time.Now().UTC().Add(time.Duration(-i)*time.Minute), 30, 700)); err != nil {
				t.Fatal(err)
			}
		}
		// More than Lite includes: 10 dollars from the plan, 2 that nobody paid.
		if err := l.RecordModelUsage(ctx, billing.ModelUsage{WorkspaceID: ws, ModelKey: "m", CostMicros: 12_000_000, IdempotencyKey: "without-limits-model-" + ws}); err != nil {
			t.Fatal(err)
		}
		if a := account(t, l, ws); a.MachineMinutesUsed != 7 || a.ModelMicrosUsed != 12_000_000 || a.MachineMinutesIncluded != 0 || a.ModelMicrosIncluded != 0 {
			t.Fatalf("%s: %d minutes and %d micros of %d and %d", plan, a.MachineMinutesUsed, a.ModelMicrosUsed, a.MachineMinutesIncluded, a.ModelMicrosIncluded)
		}
		// What a free allowance paid while this server still billed was used too. The second row of a call has no amounts but its own.
		for i, row := range []string{`'free', 0, '{"costMicros": 500000, "freeMicros": 300000}'`, `'balance', -200000, '{"costMicros": 500000}'`} {
			exec(t, store, `INSERT INTO billing_ledger (workspace_id, entry_type, source, amount_micros, quantity, idempotency_key) VALUES ($1, 'model_usage', `+row+`, $2)`, ws, fmt.Sprintf("free-%s-%d", ws, i))
		}
		if a := account(t, l, ws); a.ModelMicrosUsed != 12_500_000 {
			t.Fatalf("%s, with a free part: %d micros, want 12500000", plan, a.ModelMicrosUsed)
		}
		if any, err := l.AnythingRecorded(ctx, ws); err != nil || !any {
			t.Fatalf("%s, after it: recorded=%v, %v", plan, any, err)
		}
		if plan != billing.PlanLite {
			continue
		}
		if a := account(t, newLedger(store, billing.Options{}), ws); a.MachineMinutesUsed != 7 || a.MachineMinutesIncluded != 12_000 || a.ModelMicrosUsed != 10_000_000 || a.ModelMicrosIncluded != 10_000_000 {
			t.Fatalf("on a server that bills: %+v", a)
		}
	}
}
