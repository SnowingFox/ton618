package billing_test

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
	"github.com/SnowingFox/ton618/server/internal/testdb"
)

const overage = billing.OverageMicrosPerMachineMinute // 1,666 µ$

func openTestDB(t *testing.T) *db.DB {
	t.Helper()
	dsn := testdb.DSN(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	store, err := db.Open(ctx, dsn)
	if err != nil {
		t.Skipf("skipping billing integration test (unreachable at %s): %v", dsn, err)
	}
	t.Cleanup(store.Close)
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	return store
}

// newWorkspace creates an isolated workspace (tests across packages share the database).
func newWorkspace(t *testing.T, store *db.DB) string {
	t.Helper()
	id := "billing-test-" + uuid.NewString()[:8]
	if _, err := store.CreateWorkspace(context.Background(), protocol.Workspace{ID: id, Slug: id, Name: id}); err != nil {
		t.Fatalf("create workspace: %v", err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, id)
	})
	return id
}

// newWorkspaceAt is newWorkspace for a test whose clock stands at a fixed date. A new workspace gets its account from the
// database, in the month of the real clock. Without that one, the ledger makes it at its first use, in the month of its own.
func newWorkspaceAt(t *testing.T, store *db.DB) string {
	t.Helper()
	id := newWorkspace(t, store)
	exec(t, store, `DELETE FROM billing_accounts WHERE workspace_id = $1`, id)
	return id
}

func sizes() []billing.Size {
	out := make([]billing.Size, 0, len(machines.Sizes))
	for _, s := range machines.Sizes {
		out = append(out, billing.Size{ID: s.ID, Label: s.Label, MemoryGB: s.MemoryGB, MachineMinutesPerMinute: s.MachineMinutesPerMinute, MinPlan: s.MinPlan})
	}
	return out
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time      { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) Set(t time.Time)     { c.mu.Lock(); c.t = t; c.mu.Unlock() }
func newClock(t time.Time) *clock    { return &clock{t: t} }
func (c *clock) Add(d time.Duration) { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }
func newLedger(store *db.DB, opts billing.Options) *billing.Ledger {
	if opts.Sizes == nil {
		opts.Sizes = sizes()
	}
	return billing.NewLedger(store, opts)
}

type fakeSink struct {
	telemetry.NoopSink
	mu     sync.Mutex
	events []telemetry.Event
	audits []telemetry.AuditEntry
}

func (f *fakeSink) Event(e telemetry.Event) {
	f.mu.Lock()
	f.events = append(f.events, e)
	f.mu.Unlock()
}
func (f *fakeSink) Audit(a telemetry.AuditEntry) {
	f.mu.Lock()
	f.audits = append(f.audits, a)
	f.mu.Unlock()
}

func exec(t *testing.T, store *db.DB, sql string, args ...any) {
	t.Helper()
	if _, err := store.Pool().Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("exec %q: %v", sql, err)
	}
}

func account(t *testing.T, l *billing.Ledger, ws string) billing.AccountView {
	t.Helper()
	a, err := l.GetAccount(context.Background(), ws)
	if err != nil {
		t.Fatalf("GetAccount: %v", err)
	}
	return a
}

// everyThread is a reader who may open them all.
func everyThread(_ context.Context, ids []string) (map[string]billing.ReportThread, error) {
	out := map[string]billing.ReportThread{}
	for _, id := range ids {
		out[id] = billing.ReportThread{Code: "TH-" + id, Title: "title of " + id, ShowsCost: true}
	}
	return out, nil
}

func ledger(t *testing.T, l *billing.Ledger, ws string) []billing.LedgerEntry {
	t.Helper()
	entries, err := l.ListLedger(context.Background(), ws, everyThread, 500, 0)
	if err != nil {
		t.Fatalf("ListLedger: %v", err)
	}
	return entries
}

// balanceFromLedger is the sum of balance-source amounts: it must always equal the account
// balance.
func balanceFromLedger(entries []billing.LedgerEntry) int64 {
	var sum int64
	for _, e := range entries {
		if e.Source == billing.SourceBalance {
			sum += e.AmountMicros
		}
	}
	return sum
}

func machineUsage(ws, key string, minutes int64) billing.MachineUsage {
	return billing.MachineUsage{WorkspaceID: ws, MachineID: "m-" + key, Size: "small", MachineMinutes: minutes, IdempotencyKey: key}
}

func TestDrawdownOrderExactMicros(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	ws := newWorkspace(t, store)
	l := newLedger(store, billing.Options{})

	if _, err := l.ChangePlan(ctx, ws, billing.PlanLite, billing.Actor{Kind: "user", ID: "admin"}); err != nil {
		t.Fatalf("ChangePlan: %v", err)
	}
	// 11,990 of Lite's 12,000 machine minutes used.
	if err := l.RecordMachineUsage(ctx, machineUsage(ws, "t1", 11_990)); err != nil {
		t.Fatalf("record t1: %v", err)
	}
	a := account(t, l, ws)
	if a.MachineMinutesUsed != 11_990 || a.ModelMicrosUsed != 0 || a.BalanceMicros != 0 {
		t.Fatalf("after t1: %+v", a)
	}

	// 20 more: 10 from included minutes, 10 overage from included model credits.
	if err := l.RecordMachineUsage(ctx, machineUsage(ws, "t2", 20)); err != nil {
		t.Fatalf("record t2: %v", err)
	}
	a = account(t, l, ws)
	if a.MachineMinutesUsed != 12_000 || a.ModelMicrosUsed != 10*overage {
		t.Fatalf("after t2: used=%d model=%d", a.MachineMinutesUsed, a.ModelMicrosUsed)
	}
	entries := ledger(t, l, ws)
	var t2Included, t2Model *billing.LedgerEntry
	for i := range entries {
		e := &entries[i]
		if e.EntryType != billing.EntryMachineTime || e.MachineID != "m-t2" {
			continue
		}
		switch e.Source {
		case billing.SourceIncludedMinutes:
			t2Included = e
		case billing.SourceIncludedModel:
			t2Model = e
		}
	}
	if t2Included == nil || t2Included.MachineMinutes != 10 || t2Included.AmountMicros != 0 {
		t.Fatalf("t2 included entry: %+v", t2Included)
	}
	if t2Model == nil || t2Model.MachineMinutes != 10 || t2Model.AmountMicros != -10*overage {
		t.Fatalf("t2 model-credit entry: %+v", t2Model)
	}

	// Exhaust model credits with a billed model call, then top up $1.
	if err := l.RecordModelUsage(ctx, billing.ModelUsage{WorkspaceID: ws, ModelKey: "claude-opus-5-5", InputTokens: 1000, OutputTokens: 10,
		CostMicros: 10_000_000 - 10*overage, IdempotencyKey: "model-1"}); err != nil {
		t.Fatalf("record model: %v", err)
	}
	if _, err := l.TopUp(ctx, ws, 1_000_000, "test", billing.Actor{Kind: "user", ID: "admin"}, "topup-1"); err != nil {
		t.Fatalf("TopUp: %v", err)
	}
	// 60 overage minutes now come from balance: 60 × 1,666 = 99,960 µ$.
	if err := l.RecordMachineUsage(ctx, machineUsage(ws, "t3", 60)); err != nil {
		t.Fatalf("record t3: %v", err)
	}
	a = account(t, l, ws)
	if a.ModelMicrosUsed != 10_000_000 || a.BalanceMicros != 1_000_000-60*overage || a.OutOfCredits {
		t.Fatalf("after t3: %+v", a)
	}
	entries = ledger(t, l, ws)
	if got := balanceFromLedger(entries); got != a.BalanceMicros {
		t.Fatalf("ledger balance %d != account balance %d", got, a.BalanceMicros)
	}

	// 1,000 overage minutes cost 1,666,000 µ$ but only 900,040 remain. They ran already, so the balance goes below zero.
	sink := &fakeSink{}
	l2 := newLedger(store, billing.Options{Telemetry: sink})
	if err := l2.RecordMachineUsage(ctx, machineUsage(ws, "t4", 1000)); err != nil {
		t.Fatalf("record t4: %v", err)
	}
	a = account(t, l2, ws)
	if a.BalanceMicros != 1_000_000-1060*overage || !a.OutOfCredits || len(sink.events) != 0 {
		t.Fatalf("after t4: %+v events=%d", a, len(sink.events))
	}

	// The floor is where it ends: what is below it is flagged and nobody pays it.
	exec(t, store, `UPDATE billing_accounts SET balance_micros = balance_micros + $2 WHERE workspace_id = $1`, ws, billing.DefaultFloorMicros+2*overage-a.BalanceMicros)
	if err := l2.RecordMachineUsage(ctx, machineUsage(ws, "t5", 6)); err != nil {
		t.Fatalf("record t5: %v", err)
	}
	if a = account(t, l2, ws); a.BalanceMicros != billing.DefaultFloorMicros {
		t.Fatalf("balance = %d, want the floor", a.BalanceMicros)
	}
	var t5 *billing.LedgerEntry
	entries = ledger(t, l2, ws)
	for i := range entries {
		if entries[i].MachineID == "m-t5" {
			t5 = &entries[i]
		}
	}
	if t5 == nil || t5.Source != billing.SourceBalance || t5.AmountMicros != -2*overage || t5.MachineMinutes != 6 {
		t.Fatalf("t5 entry: %+v", t5)
	}
	if unbilled, _ := t5.Quantity["unbilledMicros"].(float64); int64(unbilled) != 4*overage {
		t.Fatalf("t5 unbilled: %+v", t5.Quantity)
	}
	if len(sink.events) != 1 || sink.events[0].Type != "billing.usage" {
		t.Fatalf("expected an out-of-credits usage event, got %+v", sink.events)
	}
}

func TestMachineMinutesFromAwakeSecondsAndSize(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	ws := newWorkspace(t, store)
	l := newLedger(store, billing.Options{})
	if _, err := l.ChangePlan(ctx, ws, billing.PlanLite, billing.Actor{}); err != nil {
		t.Fatal(err)
	}
	// Large = 4 machine minutes per minute; 61 s rounds up to 2 minutes → 8.
	if err := l.RecordMachineUsage(ctx, billing.MachineUsage{WorkspaceID: ws, MachineID: "m1", Size: "large", AwakeSeconds: 61, IdempotencyKey: "a"}); err != nil {
		t.Fatal(err)
	}
	// A wind-down with no duration charges 2 minutes: small → 2.
	if err := l.RecordMachineUsage(ctx, billing.MachineUsage{WorkspaceID: ws, MachineID: "m1", Size: "small", WindDown: true, IdempotencyKey: "b"}); err != nil {
		t.Fatal(err)
	}
	// From/To without AwakeSeconds: 3 minutes of medium (2/min) → 6.
	from := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	if err := l.RecordMachineUsage(ctx, billing.MachineUsage{WorkspaceID: ws, MachineID: "m1", Size: "medium", From: from, To: from.Add(3 * time.Minute), IdempotencyKey: "c"}); err != nil {
		t.Fatal(err)
	}
	if a := account(t, l, ws); a.MachineMinutesUsed != 8+2+6 {
		t.Fatalf("machine minutes used = %d, want 16", a.MachineMinutesUsed)
	}
	if err := l.RecordMachineUsage(ctx, billing.MachineUsage{WorkspaceID: ws, Size: "nope", AwakeSeconds: 60, IdempotencyKey: "d"}); err == nil {
		t.Fatal("unknown size without MachineMinutes should fail")
	}
}

func TestMeterCursorTrimsOverlappingWindows(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	ws := newWorkspace(t, store)
	machineID := "mc-" + uuid.NewString()[:8]
	exec(t, store, `INSERT INTO machines (id, workspace_id, name, provider, size, state) VALUES ($1, $2, 'cursor', 'docker', 'small', 'ready')`, machineID, ws)
	l := newLedger(store, billing.Options{})
	if _, err := l.ChangePlan(ctx, ws, billing.PlanLite, billing.Actor{}); err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	tick := func(key string, from, to time.Time) {
		t.Helper()
		if err := l.RecordMachineUsage(ctx, billing.MachineUsage{WorkspaceID: ws, MachineID: machineID, Size: "small", From: from, To: to,
			AwakeSeconds: int64(to.Sub(from).Seconds()), IdempotencyKey: key}); err != nil {
			t.Fatal(err)
		}
	}
	tick("k1", t0, t0.Add(2*time.Minute))                  // 2
	tick("k2", t0, t0.Add(5*time.Minute))                  // overlaps: only minutes 2..5 → 3
	tick("k3", t0.Add(time.Minute), t0.Add(4*time.Minute)) // fully billed → 0
	if a := account(t, l, ws); a.MachineMinutesUsed != 5 {
		t.Fatalf("machine minutes used = %d, want 5", a.MachineMinutesUsed)
	}
}

func TestIdempotentMachineAndModelUsage(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	ws := newWorkspace(t, store)
	l := newLedger(store, billing.Options{})
	if _, err := l.ChangePlan(ctx, ws, billing.PlanLite, billing.Actor{}); err != nil {
		t.Fatal(err)
	}
	u := billing.MachineUsage{WorkspaceID: ws, MachineID: "m1", Size: "small", AwakeSeconds: 60, IdempotencyKey: "machine:m1:1700000000"}
	for i := 0; i < 3; i++ {
		if err := l.RecordMachineUsage(ctx, u); err != nil {
			t.Fatal(err)
		}
	}
	m := billing.ModelUsage{WorkspaceID: ws, ModelKey: "k", CostMicros: 500, IdempotencyKey: "gw:req-1"}
	for i := 0; i < 3; i++ {
		if err := l.RecordModelUsage(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	a := account(t, l, ws)
	if a.MachineMinutesUsed != 1 || a.ModelMicrosUsed != 500 {
		t.Fatalf("duplicates were billed: %+v", a)
	}
	var machineRows, modelRows int
	for _, e := range ledger(t, l, ws) {
		switch e.EntryType {
		case billing.EntryMachineTime:
			machineRows++
		case billing.EntryModelUsage:
			modelRows++
		}
	}
	if machineRows != 1 || modelRows != 1 {
		t.Fatalf("ledger rows machine=%d model=%d, want 1 each", machineRows, modelRows)
	}
}

func TestConcurrentRecordingIsConsistent(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	ws := newWorkspace(t, store)
	l := newLedger(store, billing.Options{})
	if _, err := l.ChangePlan(ctx, ws, billing.PlanLite, billing.Actor{}); err != nil {
		t.Fatal(err)
	}
	// 10 included minutes left; 20 concurrent 1-minute ticks: 10 included + 10 overage.
	exec(t, store, `UPDATE billing_accounts SET machine_minutes_used = 11990 WHERE workspace_id = $1`, ws)

	var wg sync.WaitGroup
	errs := make(chan error, 20)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs <- l.RecordMachineUsage(ctx, machineUsage(ws, fmt.Sprintf("c%02d", i), 1))
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent record: %v", err)
		}
	}
	a := account(t, l, ws)
	if a.MachineMinutesUsed != 12_000 || a.ModelMicrosUsed != 10*overage {
		t.Fatalf("after concurrent ticks: used=%d model=%d", a.MachineMinutesUsed, a.ModelMicrosUsed)
	}
	var minutes, included, overMinutes, rows int64
	for _, e := range ledger(t, l, ws) {
		if e.EntryType != billing.EntryMachineTime {
			continue
		}
		rows++
		minutes += e.MachineMinutes
		if e.Source == billing.SourceIncludedMinutes {
			included += e.MachineMinutes
		} else {
			overMinutes += e.MachineMinutes
		}
	}
	if rows != 20 || minutes != 20 || included != 10 || overMinutes != 10 {
		t.Fatalf("ledger rows=%d minutes=%d included=%d over=%d", rows, minutes, included, overMinutes)
	}
}

func TestPeriodRollover(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	ws := newWorkspaceAt(t, store)
	clk := newClock(time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC))
	l := newLedger(store, billing.Options{Now: clk.Now})

	a := account(t, l, ws) // created lazily, plan free, December period
	if a.PlanID != billing.PlanFree || !a.PeriodStart.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) ||
		!a.PeriodEnd.Equal(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("initial account: %+v", a)
	}
	// Put it on Lite as of Dec 1 (the anchor day), then use some allowance.
	exec(t, store, `UPDATE billing_accounts SET plan_id = 'lite' WHERE workspace_id = $1`, ws)
	if err := l.RecordMachineUsage(ctx, machineUsage(ws, "r1", 100)); err != nil {
		t.Fatal(err)
	}
	if err := l.RecordModelUsage(ctx, billing.ModelUsage{WorkspaceID: ws, CostMicros: 1234, IdempotencyKey: "r-model"}); err != nil {
		t.Fatal(err)
	}

	// Skip to mid-March: one rollover straight to the March period.
	clk.Set(time.Date(2027, 3, 10, 9, 0, 0, 0, time.UTC))
	a = account(t, l, ws)
	if !a.PeriodStart.Equal(time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC)) || !a.PeriodEnd.Equal(time.Date(2027, 4, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("rolled period = %s – %s", a.PeriodStart, a.PeriodEnd)
	}
	if a.MachineMinutesUsed != 0 || a.ModelMicrosUsed != 0 || a.MachineMinutesIncluded != 12_000 {
		t.Fatalf("counters not reset: %+v", a)
	}
	var resets, grants int
	for _, e := range ledger(t, l, ws) {
		switch e.EntryType {
		case billing.EntryPeriodReset:
			resets++
			if prev, _ := e.Quantity["previousMachineMinutesUsed"].(float64); prev != 100 {
				t.Fatalf("period_reset quantity: %+v", e.Quantity)
			}
		case billing.EntryPlanGrant:
			grants++
			if mins, _ := e.Quantity["includedMachineMinutes"].(float64); mins != 12_000 {
				t.Fatalf("plan_grant quantity: %+v", e.Quantity)
			}
		}
	}
	if resets != 1 || grants != 1 {
		t.Fatalf("period_reset=%d plan_grant=%d, want 1 each", resets, grants)
	}
	// Reading again in the same period changes nothing.
	_ = account(t, l, ws)
	if n := len(ledger(t, l, ws)); n != 4 {
		t.Fatalf("ledger has %d entries, want 4 (machine, model, reset, grant)", n)
	}

	// A plan change anchors periods on its day; month ends clamp (Jan 31 → Feb 28 → Mar 31).
	clk.Set(time.Date(2027, 1, 31, 8, 0, 0, 0, time.UTC))
	ws2 := newWorkspace(t, store)
	if _, err := l.ChangePlan(ctx, ws2, billing.PlanPro, billing.Actor{}); err != nil {
		t.Fatal(err)
	}
	a = account(t, l, ws2)
	if !a.PeriodEnd.Equal(time.Date(2027, 2, 28, 8, 0, 0, 0, time.UTC)) {
		t.Fatalf("Jan 31 period end = %s, want Feb 28", a.PeriodEnd)
	}
	clk.Set(time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC))
	a = account(t, l, ws2)
	if !a.PeriodStart.Equal(time.Date(2027, 2, 28, 8, 0, 0, 0, time.UTC)) || !a.PeriodEnd.Equal(time.Date(2027, 3, 31, 8, 0, 0, 0, time.UTC)) {
		t.Fatalf("anchored rollover = %s – %s", a.PeriodStart, a.PeriodEnd)
	}
}

func TestAdmitMachineMatrix(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	l := newLedger(store, billing.Options{})

	type setup struct {
		plan     string
		balance  int64
		minsUsed int64 // -1 = all included minutes used
		model    int64 // -1 = all included model credits used
	}
	cases := []struct {
		name  string
		setup setup
		size  string
		awake int
		code  string // "" = allowed
	}{
		{"free without balance", setup{plan: "free"}, "small", 0, billing.CodeNoPlan},
		{"free with balance: its largest size", setup{plan: "free", balance: 5_000_000}, "medium", 0, ""},
		{"free with balance: large locked", setup{plan: "free", balance: 5_000_000}, "large", 0, billing.CodePlanSizeLocked},
		{"free with balance: 8 GB cap", setup{plan: "free", balance: 5_000_000}, "medium", 1, billing.CodeMemoryCap},
		{"lite large", setup{plan: "lite"}, "large", 0, ""},
		{"lite ultra locked", setup{plan: "lite"}, "ultra", 0, billing.CodePlanSizeLocked},
		{"lite over cap", setup{plan: "lite"}, "large", 1, billing.CodeMemoryCap},
		{"pro exactly at cap", setup{plan: "pro"}, "ultra", 32, ""},
		{"pro over cap", setup{plan: "pro"}, "ultra", 33, billing.CodeMemoryCap},
		{"pro hyper locked", setup{plan: "pro"}, "hyper", 0, billing.CodePlanSizeLocked},
		{"max hyper locked", setup{plan: "max"}, "hyper", 0, billing.CodePlanSizeLocked},
		{"enterprise bigguy with balance", setup{plan: "enterprise", balance: 1}, "bigguy", 0, ""},
		{"lite minutes used, model credits left", setup{plan: "lite", minsUsed: -1}, "small", 0, ""},
		{"lite out of credits", setup{plan: "lite", minsUsed: -1, model: -1}, "small", 0, billing.CodeOutOfCredits},
		{"lite out of included, balance left", setup{plan: "lite", minsUsed: -1, model: -1, balance: 1}, "small", 0, ""},
		{"lite below zero, minutes left", setup{plan: "lite", balance: -1}, "small", 0, ""},
		{"lite below zero, nothing left", setup{plan: "lite", minsUsed: -1, model: -1, balance: -1}, "small", 0, billing.CodeOutOfCredits},
		{"unknown size", setup{plan: "pro"}, "giant", 0, billing.CodeUnknownSize},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ws := newWorkspace(t, store)
			_ = account(t, l, ws)
			exec(t, store, `
				UPDATE billing_accounts a SET plan_id = $2, balance_micros = $3,
					machine_minutes_used = CASE WHEN $4 < 0 THEN p.included_machine_minutes ELSE $4 END,
					model_micros_used = CASE WHEN $5 < 0 THEN p.included_model_micros ELSE $5 END
				FROM billing_plans p WHERE p.id = $2 AND a.workspace_id = $1
			`, ws, tc.setup.plan, tc.setup.balance, tc.setup.minsUsed, tc.setup.model)
			got := l.AdmitMachine(ctx, ws, tc.size, tc.awake)
			if tc.code == "" && !got.Allowed {
				t.Fatalf("want allowed, got %+v", got)
			}
			if tc.code != "" && (got.Allowed || got.Code != tc.code || got.Message == "") {
				t.Fatalf("want %s, got %+v", tc.code, got)
			}
		})
	}
	ws := newWorkspace(t, store)
	if got := l.AdmitMachine(ctx, ws, "small", 0); got.Code != billing.CodeNoPlan || got.Message != "Choose a plan or add balance to start cloud machines" {
		t.Fatalf("no_plan message: %+v", got)
	}
}

func TestAwakeMemoryFromMachines(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	ws := newWorkspace(t, store)
	awake := []string{"provisioning", "booting", "ready", "checkpointing", "stopping", "waking"}
	l := newLedger(store, billing.Options{AwakeMemory: billing.AwakeMemoryFromDB(store, sizes(), awake)})
	for i, m := range []struct{ size, state string }{
		{"large", "ready"}, {"large", "booting"}, {"ultra", "ready"}, {"small", "sleeping"}, {"hyper", "hibernated"},
	} {
		exec(t, store, `INSERT INTO machines (id, workspace_id, name, provider, size, state) VALUES ($1, $2, $3, 'docker', $4, $5)`,
			fmt.Sprintf("%s-m%d", ws, i), ws, fmt.Sprintf("m%d", i), m.size, m.state)
	}
	if _, err := l.ChangePlan(ctx, ws, billing.PlanLite, billing.Actor{}); err != nil {
		t.Fatal(err)
	}
	a := account(t, l, ws)
	if a.AwakeMemoryGB != 16+16+32 {
		t.Fatalf("awake memory = %d, want 64", a.AwakeMemoryGB)
	}
	// Negative awakeMemoryGB means "look it up". Pro has 64 GB, and they are taken.
	if _, err := l.ChangePlan(ctx, ws, billing.PlanPro, billing.Actor{}); err != nil {
		t.Fatal(err)
	}
	if got := l.AdmitMachine(ctx, ws, "small", -1); got.Code != billing.CodeMemoryCap {
		t.Fatalf("small on pro with 64 GB awake: %+v", got)
	}
	exec(t, store, `UPDATE machines SET state = 'sleeping' WHERE workspace_id = $1 AND state = 'ready' AND size = 'ultra'`, ws)
	if got := l.AdmitMachine(ctx, ws, "ultra", -1); !got.Allowed {
		t.Fatalf("ultra on pro with 32 GB awake: %+v", got)
	}
}

func TestModelUsageBYOKAndAdmitModel(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	ws := newWorkspace(t, store)
	l := newLedger(store, billing.Options{})

	// Free plan, no balance: billed model calls are refused; BYOK is recorded at $0.
	if got := l.AdmitModel(ctx, ws, "", ""); got.Allowed || got.Code != billing.CodeOutOfCredits {
		t.Fatalf("AdmitModel on free: %+v", got)
	}
	if err := l.RecordModelUsage(ctx, billing.ModelUsage{WorkspaceID: ws, ModelKey: "claude-opus-5-5", InputTokens: 1200, OutputTokens: 300,
		CostMicros: 99_000, BYOK: true, ThreadID: "th-1", IdempotencyKey: "byok-1"}); err != nil {
		t.Fatal(err)
	}
	a := account(t, l, ws)
	if a.BalanceMicros != 0 || a.ModelMicrosUsed != 0 {
		t.Fatalf("BYOK changed the account: %+v", a)
	}
	entries := ledger(t, l, ws)
	if len(entries) != 1 || entries[0].Source != billing.SourceExternal || entries[0].AmountMicros != 0 ||
		entries[0].ModelKey != "claude-opus-5-5" || entries[0].ThreadID != "th-1" {
		t.Fatalf("BYOK ledger: %+v", entries)
	}
	if in, _ := entries[0].Quantity["inputTokens"].(float64); in != 1200 {
		t.Fatalf("BYOK tokens not recorded: %+v", entries[0].Quantity)
	}

	// With balance: billed calls draw the balance.
	if _, err := l.TopUp(ctx, ws, 100_000, "", billing.Actor{}, ""); err != nil {
		t.Fatal(err)
	}
	if got := l.AdmitModel(ctx, ws, "", ""); !got.Allowed {
		t.Fatalf("AdmitModel with balance: %+v", got)
	}
	if err := l.RecordModelUsage(ctx, billing.ModelUsage{WorkspaceID: ws, ModelKey: "m", CostMicros: 40_000, IdempotencyKey: "billed-1"}); err != nil {
		t.Fatal(err)
	}
	if a := account(t, l, ws); a.BalanceMicros != 60_000 {
		t.Fatalf("balance = %d, want 60000", a.BalanceMicros)
	}
}

func TestTopUpAndChangePlan(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	ws := newWorkspace(t, store)
	sink := &fakeSink{}
	l := newLedger(store, billing.Options{Telemetry: sink})
	admin := billing.Actor{Kind: "user", ID: "u-admin"}

	a, err := l.TopUp(ctx, ws, 20_000_000, "Invoice 42", admin, "idem-1")
	if err != nil || a.BalanceMicros != 20_000_000 {
		t.Fatalf("TopUp: %+v %v", a, err)
	}
	if a, err = l.TopUp(ctx, ws, 20_000_000, "Invoice 42", admin, "idem-1"); err != nil || a.BalanceMicros != 20_000_000 {
		t.Fatalf("retried TopUp added twice: %+v %v", a, err)
	}
	for _, bad := range []int64{0, -5, billing.MaxTopUpMicros + 1} {
		if _, err := l.TopUp(ctx, ws, bad, "", admin, ""); err == nil {
			t.Fatalf("TopUp(%d) should fail", bad)
		}
	}
	entries := ledger(t, l, ws)
	if len(entries) != 1 || entries[0].EntryType != billing.EntryTopUp || entries[0].AmountMicros != 20_000_000 ||
		entries[0].UserID != "u-admin" || entries[0].Description != "Invoice 42" {
		t.Fatalf("top-up ledger: %+v", entries)
	}

	if _, err := l.ChangePlan(ctx, ws, "platinum", admin); err == nil {
		t.Fatal("unknown plan should fail")
	}
	before := time.Now().UTC().Add(-time.Second)
	a, err = l.ChangePlan(ctx, ws, billing.PlanPro, admin)
	if err != nil || a.PlanID != billing.PlanPro || a.Plan.MemoryCapGB != 64 || a.MachineMinutesIncluded != 60_000 ||
		a.ModelMicrosIncluded != 50_000_000 || a.PeriodStart.Before(before) || a.BalanceMicros != 20_000_000 {
		t.Fatalf("ChangePlan: %+v %v", a, err)
	}
	if _, err := l.ChangePlan(ctx, ws, billing.PlanPro, admin); err != nil {
		t.Fatal(err)
	}
	var changes, grants int
	for _, e := range ledger(t, l, ws) {
		switch e.EntryType {
		case billing.EntryPlanChange:
			changes++
		case billing.EntryPlanGrant:
			grants++
		}
	}
	if changes != 1 || grants != 1 {
		t.Fatalf("plan_change=%d plan_grant=%d, want 1 each (same-plan change is a no-op)", changes, grants)
	}
	var actions []string
	for _, au := range sink.audits {
		actions = append(actions, au.Action)
	}
	if fmt.Sprint(actions) != "[billing.topup billing.plan_change]" {
		t.Fatalf("audits = %v", actions)
	}
}

func TestDefaultPlanOnFirstUse(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	for _, plan := range []string{"", billing.PlanFree, "platinum"} {
		ws := newWorkspace(t, store)
		l := newLedger(store, billing.Options{DefaultPlan: plan})
		if a := account(t, l, ws); a.PlanID != billing.PlanFree || a.DefaultPlan != "" || !a.OfficialRoutes || !a.BillingEnforced || len(ledger(t, l, ws)) != 0 {
			t.Fatalf("default %q: %+v", plan, a)
		}
	}

	opts := billing.Options{DefaultPlan: billing.PlanMax, NotEnforced: true, OfficialRoutesOff: true}
	l := newLedger(store, opts)
	ws := newWorkspace(t, store)
	if a, err := store.GetBillingAccount(ctx, ws); err != nil || a.PlanID != billing.PlanFree {
		t.Fatalf("workspace creation should not grant a plan: %+v, %v", a, err)
	}
	// Usage may load before Billing. Both must see the grant immediately, exactly once.
	summary, err := l.UsageSummary(ctx, ws, billing.SummaryQuery{})
	if err != nil || summary.PlanID != billing.PlanMax || summary.Allowances[1].Remaining != 120_000 {
		t.Fatalf("first Usage read: %s, %+v, %v", summary.PlanID, summary.Allowances, err)
	}
	if a := account(t, l, ws); a.PlanID != billing.PlanMax || a.Plan.ID != billing.PlanMax || a.DefaultPlan != billing.PlanMax || a.MachineMinutesIncluded != 0 || a.BillingEnforced || a.OfficialRoutes {
		t.Fatalf("first Billing read: %+v", a)
	}
	if err := l.SeedDefaultPlan(ctx, ws, billing.PlanMax); err != nil {
		t.Fatal(err)
	}
	if entries := ledger(t, l, ws); len(entries) != 0 {
		t.Fatalf("nobody has these limits, so nobody reads about them: %+v", entries)
	}
	written := newLedger(store, billing.Options{}) // reads them all
	if entries := ledger(t, written, ws); len(entries) != 2 || entries[0].EntryType != billing.EntryPlanGrant || entries[1].EntryType != billing.EntryPlanChange || entries[1].UserID != "" {
		t.Fatalf("expected one system change and grant: %+v", entries)
	}
	if _, err := l.ChangePlan(ctx, ws, billing.PlanFree, billing.Actor{Kind: "user", ID: "admin"}); err != nil {
		t.Fatal(err)
	}
	downgraded := account(t, newLedger(store, opts), ws)
	if downgraded.PlanID != billing.PlanFree || len(ledger(t, written, ws)) != 3 {
		t.Fatalf("explicit downgrade reverted on restart: %+v", downgraded)
	}
	// Subsequent reads on a downgraded Free workspace must stay on the read-only fast path
	// without rewriting billing_accounts.updated_at.
	later := newClock(downgraded.UpdatedAt.Add(time.Minute))
	laterOpts := opts
	laterOpts.Now = later.Now
	if again := account(t, newLedger(store, laterOpts), ws); again.PlanID != billing.PlanFree || !again.UpdatedAt.Equal(downgraded.UpdatedAt) {
		t.Fatalf("read rewrote downgraded Free account: got %v, want %v", again.UpdatedAt, downgraded.UpdatedAt)
	}

	// Explicit SeedDefaultPlan honors its own planID (case-insensitively) even when Options.DefaultPlan is set.
	wsSeed := newWorkspace(t, store)
	lLite := newLedger(store, billing.Options{DefaultPlan: billing.PlanLite})
	if err := lLite.SeedDefaultPlan(ctx, wsSeed, "PRO"); err != nil {
		t.Fatalf("explicit SeedDefaultPlan(PRO): %v", err)
	}
	if a := account(t, lLite, wsSeed); a.PlanID != billing.PlanPro {
		t.Fatalf("explicit SeedDefaultPlan got %s, want pro", a.PlanID)
	}
	if err := lLite.SeedDefaultPlan(ctx, newWorkspace(t, store), "invalid"); err == nil {
		t.Fatal("explicit SeedDefaultPlan with invalid plan should fail even when Options.DefaultPlan is set")
	}

	// A missing account is created lazily on the first debit. Bill against Max, not Free.
	ws = newWorkspace(t, store)
	exec(t, store, `DELETE FROM billing_accounts WHERE workspace_id = $1`, ws)
	if err := l.RecordMachineUsage(ctx, machineUsage(ws, "first-usage", 3)); err != nil {
		t.Fatal(err)
	}
	if a := account(t, l, ws); a.PlanID != billing.PlanMax || a.MachineMinutesUsed != 3 || a.BalanceMicros != 0 {
		t.Fatalf("lazy account: %+v", a)
	}
}

func TestDefaultPlanPreservesExistingChoices(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	l := newLedger(store, billing.Options{DefaultPlan: billing.PlanMax})
	for _, kind := range []string{billing.EntryPlanChange, billing.EntryPlanGrant} {
		ws := newWorkspace(t, store)
		err := store.WithBillingAccountLock(ctx, ws, func(tx *db.BillingTx, _ db.BillingAccount) error {
			_, _, err := tx.InsertLedger(ctx, db.BillingLedgerEntry{EntryType: kind, IdempotencyKey: ws, CreatedAt: time.Now()})
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := l.SeedDefaultPlan(ctx, ws, billing.PlanMax); err != nil {
			t.Fatal(err)
		}
		if a := account(t, l, ws); a.PlanID != billing.PlanFree || len(ledger(t, l, ws)) != 1 {
			t.Fatalf("overrode %s: %+v", kind, a)
		}
	}
	ws := newWorkspace(t, store)
	if _, err := newLedger(store, billing.Options{}).ChangePlan(ctx, ws, billing.PlanPro, billing.Actor{}); err != nil {
		t.Fatal(err)
	}
	if a := account(t, l, ws); a.PlanID != billing.PlanPro {
		t.Fatalf("overrode Pro: %+v", a)
	}
}

func TestSeedDefaultPlan(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	ws := newWorkspace(t, store)
	l := newLedger(store, billing.Options{})
	if err := l.SeedDefaultPlan(ctx, ws, "lite"); err != nil {
		t.Fatal(err)
	}
	if a := account(t, l, ws); a.PlanID != billing.PlanLite {
		t.Fatalf("plan = %s, want lite", a.PlanID)
	}
	if err := l.SeedDefaultPlan(ctx, ws, "pro"); err != nil {
		t.Fatal(err)
	}
	if a := account(t, l, ws); a.PlanID != billing.PlanLite {
		t.Fatalf("a seeded workspace was moved again: %s", a.PlanID)
	}
	// An admin moving back to free is respected on the next boot.
	if _, err := l.ChangePlan(ctx, ws, billing.PlanFree, billing.Actor{}); err != nil {
		t.Fatal(err)
	}
	if err := l.SeedDefaultPlan(ctx, ws, "lite"); err != nil {
		t.Fatal(err)
	}
	if a := account(t, l, ws); a.PlanID != billing.PlanFree {
		t.Fatalf("seed overrode an admin's choice: %s", a.PlanID)
	}
	if err := l.SeedDefaultPlan(ctx, newWorkspace(t, store), "platinum"); err == nil {
		t.Fatal("unknown default plan should fail")
	}
	if err := l.SeedDefaultPlan(ctx, newWorkspace(t, store), ""); err != nil {
		t.Fatal(err)
	}
}

func TestUsageReportGrouping(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	ws := newWorkspace(t, store)
	clk := newClock(time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC))
	l := newLedger(store, billing.Options{Now: clk.Now})
	if _, err := l.ChangePlan(ctx, ws, billing.PlanLite, billing.Actor{}); err != nil {
		t.Fatal(err)
	}
	machineID := ws + "-mA"
	exec(t, store, `INSERT INTO machines (id, workspace_id, name, provider, size, state) VALUES ($1, $2, 'Build box', 'docker', 'small', 'ready')`, machineID, ws)

	if err := l.RecordMachineUsage(ctx, billing.MachineUsage{WorkspaceID: ws, MachineID: machineID, ThreadID: "th-1", Size: "small", MachineMinutes: 10, IdempotencyKey: "u1"}); err != nil {
		t.Fatal(err)
	}
	if err := l.RecordModelUsage(ctx, billing.ModelUsage{WorkspaceID: ws, UserID: "alice", ThreadID: "th-1", ModelKey: "opus", InputTokens: 100, OutputTokens: 10, CostMicros: 3000, IdempotencyKey: "u2"}); err != nil {
		t.Fatal(err)
	}
	clk.Set(time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC))
	if err := l.RecordModelUsage(ctx, billing.ModelUsage{WorkspaceID: ws, UserID: "bob", ThreadID: "th-2", ModelKey: "sonnet", InputTokens: 50, OutputTokens: 5, BYOK: true, IdempotencyKey: "u3"}); err != nil {
		t.Fatal(err)
	}
	if err := l.RecordModelUsage(ctx, billing.ModelUsage{WorkspaceID: ws, UserID: "alice", ThreadID: "th-2", ModelKey: "opus", InputTokens: 200, OutputTokens: 20, CostMicros: 6000, IdempotencyKey: "u4"}); err != nil {
		t.Fatal(err)
	}

	from, to := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	report := func(group string) billing.UsageReport {
		t.Helper()
		r, err := l.UsageReport(ctx, ws, everyThread, from, to, group)
		if err != nil {
			t.Fatalf("UsageReport(%s): %v", group, err)
		}
		if r.Totals.MachineMinutes != 10 || r.Totals.ModelMicros != 9000 || r.Totals.InputTokens != 350 ||
			r.Totals.OutputTokens != 35 || r.Totals.BYOKTokens != 55 || r.Totals.MachineMicros != 0 {
			t.Fatalf("%s totals: %+v", group, r.Totals)
		}
		return r
	}
	byKey := func(r billing.UsageReport) map[string]billing.UsageBucket {
		out := map[string]billing.UsageBucket{}
		for _, b := range r.Buckets {
			out[b.Key] = b
		}
		return out
	}

	day := byKey(report("day"))
	if day["2026-12-09"].ModelMicros != 3000 || day["2026-12-09"].MachineMinutes != 10 || day["2026-12-10"].ModelMicros != 6000 || len(day) != 2 {
		t.Fatalf("by day: %+v", day)
	}
	model := byKey(report("model"))
	if model["opus"].ModelMicros != 9000 || model["opus"].InputTokens != 300 || model["sonnet"].BYOKTokens != 55 || model["sonnet"].ModelMicros != 0 {
		t.Fatalf("by model: %+v", model)
	}
	machine := byKey(report("machine"))
	if machine[machineID].MachineMinutes != 10 || machine[machineID].Label != "Build box" {
		t.Fatalf("by machine: %+v", machine)
	}
	thread := byKey(report("thread"))
	if thread["th-1"].ModelMicros != 3000 || thread["th-1"].MachineMinutes != 10 || thread["th-2"].ModelMicros != 6000 {
		t.Fatalf("by thread: %+v", thread)
	}
	member := byKey(report("member"))
	if member["alice"].ModelMicros != 9000 || member["bob"].BYOKTokens != 55 {
		t.Fatalf("by member: %+v", member)
	}

	if _, err := l.UsageReport(ctx, ws, everyThread, from, to, "project"); err == nil {
		t.Fatal("unknown grouping should fail")
	}
	if _, err := l.UsageReport(ctx, ws, everyThread, to, from, "day"); err == nil {
		t.Fatal("inverted range should fail")
	}
	// Defaults: current period start → now.
	clk.Add(time.Minute)
	r, err := l.UsageReport(ctx, ws, everyThread, time.Time{}, time.Time{}, "")
	if err != nil || r.GroupBy != "day" || r.Totals.ModelMicros != 9000 {
		t.Fatalf("default report: %+v %v", r, err)
	}
}

func TestBroadcastThrottled(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	ws := newWorkspace(t, store)
	var count atomic.Int32
	l := newLedger(store, billing.Options{
		Broadcast: func(ev protocol.WorkspaceEvent) {
			if ev.Type == "billing.updated" {
				count.Add(1)
			}
		},
		BroadcastInterval: 150 * time.Millisecond,
	})
	if _, err := l.ChangePlan(ctx, ws, billing.PlanLite, billing.Actor{}); err != nil { // 1: immediate
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ { // coalesced into one trailing event
		if err := l.RecordMachineUsage(ctx, machineUsage(ws, fmt.Sprintf("b%d", i), 1)); err != nil {
			t.Fatal(err)
		}
	}
	if got := count.Load(); got != 1 {
		t.Fatalf("immediate events = %d, want 1", got)
	}
	time.Sleep(300 * time.Millisecond)
	if got := count.Load(); got != 2 {
		t.Fatalf("events after the interval = %d, want 2", got)
	}
}
