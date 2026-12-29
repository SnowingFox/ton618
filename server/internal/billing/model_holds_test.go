package billing_test

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/billing"
)

// Official is billed: reserve before the call, settle after, never below zero.

func TestReserveModelRefusesWithoutCredits(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	ws := newWorkspace(t, store)
	l := newLedger(store, billing.Options{})

	// Free plan, no balance: nothing to reserve.
	if _, adm := l.ReserveModel(ctx, ws, "u1", "", "req-none", 10_000, 0); adm.Allowed || adm.Code != billing.CodeOutOfCredits {
		t.Fatalf("reserve with no credits: %+v", adm)
	}
	if entries := ledger(t, l, ws); len(entries) != 0 {
		t.Fatalf("a refused reservation wrote the ledger: %+v", entries)
	}

	// A small balance: the hold is capped at what is left.
	if _, err := l.TopUp(ctx, ws, 5_000, "", billing.Actor{}, ""); err != nil {
		t.Fatal(err)
	}
	h, adm := l.ReserveModel(ctx, ws, "u1", "", "req-small", 10_000, 0)
	if !adm.Allowed || h.Micros != 5_000 {
		t.Fatalf("hold = %+v %+v, want 5000 allowed", h, adm)
	}
	// Everything left is held: a second request is refused until the first settles.
	if _, adm := l.ReserveModel(ctx, ws, "u2", "", "req-second", 1, 0); adm.Allowed {
		t.Fatalf("second reservation got credits already held: %+v", adm)
	}
	// Reserving the same request again returns the same hold.
	if h2, adm := l.ReserveModel(ctx, ws, "u1", "", "req-small", 10_000, 0); !adm.Allowed || h2.Micros != 5_000 {
		t.Fatalf("repeat reserve: %+v %+v", h2, adm)
	}
}

func TestSettleModelCapsAtHoldAndNeverGoesNegative(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	ws := newWorkspace(t, store)
	l := newLedger(store, billing.Options{})
	if _, err := l.TopUp(ctx, ws, 50_000, "", billing.Actor{}, ""); err != nil {
		t.Fatal(err)
	}
	h, adm := l.ReserveModel(ctx, ws, "u1", "", "req-1", 20_000, 0)
	if !adm.Allowed || h.Micros != 20_000 {
		t.Fatalf("reserve: %+v %+v", h, adm)
	}
	// The call cost more than was held (the stream was stopped at the hold): only the hold is
	// charged, the rest is recorded as unbilled.
	charged, err := l.SettleModel(ctx, "req-1", billing.ModelUsage{WorkspaceID: ws, UserID: "u1", ModelKey: "deepseek/deepseek-v4-pro-0813",
		InputTokens: 10, OutputTokens: 10, CostMicros: 26_000})
	if err != nil || charged != 20_000 {
		t.Fatalf("settle = %d, %v; want 20000", charged, err)
	}
	a := account(t, l, ws)
	if a.BalanceMicros != 30_000 {
		t.Fatalf("balance = %d, want 30000", a.BalanceMicros)
	}
	entries := ledger(t, l, ws)
	if got := balanceFromLedger(entries); got != a.BalanceMicros {
		t.Fatalf("ledger balance %d != account %d", got, a.BalanceMicros)
	}
	var usage *billing.LedgerEntry
	for i := range entries {
		if entries[i].EntryType == billing.EntryModelUsage {
			usage = &entries[i]
		}
	}
	if usage == nil || usage.UserID != "u1" {
		t.Fatalf("usage entry missing or not per user: %+v", entries)
	}
	// Settling again charges nothing.
	if charged, err := l.SettleModel(ctx, "req-1", billing.ModelUsage{WorkspaceID: ws, CostMicros: 26_000}); err != nil || charged != 0 {
		t.Fatalf("double settle = %d, %v", charged, err)
	}
	if a := account(t, l, ws); a.BalanceMicros != 30_000 {
		t.Fatalf("double settle changed the balance: %d", a.BalanceMicros)
	}
	// A failed call releases its hold without a charge.
	if _, adm := l.ReserveModel(ctx, ws, "u1", "", "req-2", 30_000, 0); !adm.Allowed {
		t.Fatal(adm)
	}
	if err := l.ReleaseModel(ctx, ws, "req-2"); err != nil {
		t.Fatal(err)
	}
	if _, adm := l.ReserveModel(ctx, ws, "u1", "", "req-3", 30_000, 0); !adm.Allowed {
		t.Fatalf("released hold still counts: %+v", adm)
	}
}

func TestExtendModelReservationStopsMidStream(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	ws := newWorkspace(t, store)
	l := newLedger(store, billing.Options{})
	if _, err := l.TopUp(ctx, ws, 12_000, "", billing.Actor{}, ""); err != nil {
		t.Fatal(err)
	}
	if _, adm := l.ReserveModel(ctx, ws, "u1", "", "req-stream", 4_000, 0); !adm.Allowed {
		t.Fatal(adm)
	}
	// Tokens arrive: the hold grows while credits last.
	if got, err := l.ExtendModelReservation(ctx, ws, "req-stream", 9_000); err != nil || got != 9_000 {
		t.Fatalf("extend to 9000 = %d, %v", got, err)
	}
	// Past the balance: the hold stops at what is left, which tells the gateway to stop.
	got, err := l.ExtendModelReservation(ctx, ws, "req-stream", 20_000)
	if err != nil || got != 12_000 {
		t.Fatalf("extend past credits = %d, %v; want 12000", got, err)
	}
	charged, err := l.SettleModel(ctx, "req-stream", billing.ModelUsage{WorkspaceID: ws, CostMicros: 20_000})
	if err != nil || charged != 12_000 {
		t.Fatalf("settle = %d, %v", charged, err)
	}
	if a := account(t, l, ws); a.BalanceMicros != 0 {
		t.Fatalf("balance = %d, want 0 (never negative)", a.BalanceMicros)
	}
	if _, adm := l.ReserveModel(ctx, ws, "u1", "", "req-after", 1, 0); adm.Allowed || adm.Code != billing.CodeOutOfCredits {
		t.Fatalf("reserve after exhaustion: %+v", adm)
	}
}

func TestConcurrentReservationsNeverOverspend(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	ws := newWorkspace(t, store)
	l := newLedger(store, billing.Options{})
	const balance = 100_000
	if _, err := l.TopUp(ctx, ws, balance, "", billing.Actor{}, ""); err != nil {
		t.Fatal(err)
	}
	// 20 streams each want 15,000 and then cost 15,000: at most 100,000 can be held and charged.
	var wg sync.WaitGroup
	var heldTotal, chargedTotal atomic.Int64
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			id := fmt.Sprintf("req-c-%d", i)
			h, adm := l.ReserveModel(ctx, ws, "u1", "", id, 15_000, 0)
			if !adm.Allowed {
				return
			}
			heldTotal.Add(h.Micros)
			c, err := l.SettleModel(ctx, id, billing.ModelUsage{WorkspaceID: ws, CostMicros: 15_000})
			if err != nil {
				t.Errorf("settle %s: %v", id, err)
			}
			chargedTotal.Add(c)
		}(i)
	}
	wg.Wait()
	if chargedTotal.Load() > balance {
		t.Fatalf("charged %d over a %d balance", chargedTotal.Load(), balance)
	}
	a := account(t, l, ws)
	if a.BalanceMicros < 0 {
		t.Fatalf("balance went negative: %d", a.BalanceMicros)
	}
	if a.BalanceMicros != balance-chargedTotal.Load() {
		t.Fatalf("balance %d != %d - charged %d", a.BalanceMicros, balance, chargedTotal.Load())
	}
	if got := balanceFromLedger(ledger(t, l, ws)); got != a.BalanceMicros {
		t.Fatalf("ledger balance %d != account %d", got, a.BalanceMicros)
	}
}

func TestRecordModelEstimateIsNeverBilled(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	ws := newWorkspace(t, store)
	l := newLedger(store, billing.Options{})
	if _, err := l.TopUp(ctx, ws, 10_000, "", billing.Actor{}, ""); err != nil {
		t.Fatal(err)
	}
	if err := l.RecordModelEstimate(ctx, billing.ModelUsage{WorkspaceID: ws, UserID: "owner", ModelKey: "openai/gpt-6.3-astra",
		InputTokens: 1000, OutputTokens: 500, CostMicros: 77_000, IdempotencyKey: "gw:est-1"}); err != nil {
		t.Fatal(err)
	}
	a := account(t, l, ws)
	if a.BalanceMicros != 10_000 || a.ModelMicrosUsed != 0 {
		t.Fatalf("estimate drew credits: %+v", a)
	}
	for _, e := range ledger(t, l, ws) {
		if e.EntryType == billing.EntryModelUsage && (e.AmountMicros != 0 || e.Source != billing.SourceExternal) {
			t.Fatalf("estimate is a debit: %+v", e)
		}
	}
}

// A stream whose cost stays under its hold must not lose the hold after HoldTTL: every extend
// call refreshes the expiry, even when the hold doesn't grow.
func TestExtendWithinHoldRefreshesExpiry(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	ws := newWorkspace(t, store)
	l := newLedger(store, billing.Options{})
	if _, err := l.TopUp(ctx, ws, 10_000, "", billing.Actor{}, ""); err != nil {
		t.Fatal(err)
	}
	if _, adm := l.ReserveModel(ctx, ws, "u1", "", "req-long", 8_000, 0); !adm.Allowed {
		t.Fatal(adm)
	}
	// Age the hold to just before its TTL.
	if _, err := store.Pool().Exec(ctx, `UPDATE billing_model_holds SET expires_at = NOW() + interval '5 seconds' WHERE id = 'req-long'`); err != nil {
		t.Fatal(err)
	}
	if got, err := l.ExtendModelReservation(ctx, ws, "req-long", 3_000); err != nil || got != 8_000 {
		t.Fatalf("extend within hold = %d, %v", got, err)
	}
	var left float64
	if err := store.Pool().QueryRow(ctx, `SELECT EXTRACT(EPOCH FROM expires_at - NOW()) FROM billing_model_holds WHERE id = 'req-long'`).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left < float64(billing.HoldTTL/time.Second)-60 {
		t.Fatalf("hold expiry not refreshed: %.0fs left", left)
	}
}
