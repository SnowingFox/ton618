package billing_test

import (
	"context"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

const usd = billing.MicrosPerUSD

// billedTurn is a running turn that began with credits, or without.
func billedTurn(t *testing.T, store *db.DB, ws string, onCredits bool) string {
	t.Helper()
	target, err := store.EnsureCloudTarget(context.Background(), ws)
	if err != nil {
		t.Fatal(err)
	}
	th, err := store.CreateThread(context.Background(), protocol.Thread{WorkspaceID: ws, TargetID: target.ID, Title: "billed", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	tr, err := store.CreateTurn(context.Background(), protocol.TurnRecord{ThreadID: th.ID, UserMessage: "work", Status: protocol.TurnStatusRunning, OnCredits: onCredits})
	if err != nil {
		t.Fatal(err)
	}
	return tr.ID
}

func topUp(t *testing.T, l *billing.Ledger, ws string, micros int64) {
	t.Helper()
	if _, err := l.TopUp(context.Background(), ws, micros, "test", billing.Actor{Kind: "user", ID: "admin"}, uuid.NewString()); err != nil {
		t.Fatal(err)
	}
}

func pauseCode(t *testing.T, l *billing.Ledger, ws, user string, b billing.Billed) string {
	t.Helper()
	p, _, err := l.WorkPause(context.Background(), ws, user, b)
	if err != nil {
		t.Fatal(err)
	}
	if p == nil {
		return ""
	}
	return p.Code
}

// Two turns that began with credits end the balance at the same time. Both may finish, together they go no lower than the floor,
// and then nothing new starts until a top-up.
func TestTwoTurnsEndTheBalanceAtOnce(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	ws := newWorkspace(t, store)
	l, other := newLedger(store, billing.Options{}), newLedger(store, billing.Options{}) // two servers
	topUp(t, l, ws, usd)
	turns := []string{billedTurn(t, store, ws, true), billedTurn(t, store, ws, true)}
	if code := pauseCode(t, l, ws, "u1", billing.Billed{Official: true}); code != "" {
		t.Fatalf("with a balance: %s", code)
	}

	var wg sync.WaitGroup
	var mu sync.Mutex
	paid, refused := 0, 0
	for i, turn := range turns {
		for range 8 { // each call holds and costs 2 USD: 1 USD and the 10 below it are enough for 5 and a half
			wg.Go(func() {
				srv, req := []*billing.Ledger{l, other}[i], uuid.NewString()
				h, adm := srv.ReserveModel(ctx, ws, "u1", turn, req, 2*usd, 2*usd)
				if !adm.Allowed {
					mu.Lock()
					refused++
					mu.Unlock()
					return
				}
				if _, err := srv.SettleModel(ctx, h.ID, billing.ModelUsage{WorkspaceID: ws, UserID: "u1", TurnID: turn, ModelKey: "m", CostMicros: 2 * usd}); err != nil {
					t.Error(err)
				}
				mu.Lock()
				paid++
				mu.Unlock()
			})
		}
	}
	wg.Wait()
	a := account(t, l, ws)
	if a.BalanceMicros < billing.DefaultFloorMicros || a.BalanceMicros != usd-int64(paid)*2*usd || refused == 0 {
		t.Fatalf("balance %d after %d paid and %d refused calls", a.BalanceMicros, paid, refused)
	}
	if got := balanceFromLedger(ledger(t, l, ws)); got != a.BalanceMicros {
		t.Fatalf("the ledger says %d, the account %d", got, a.BalanceMicros)
	}
	for _, b := range []billing.Billed{{Official: true}, {Cloud: true}} {
		if code := pauseCode(t, l, ws, "u1", b); code != billing.CodeOutOfCredits {
			t.Errorf("%+v below zero: %q", b, code)
		}
	}
	if code := pauseCode(t, l, ws, "u1", billing.Billed{}); code != "" {
		t.Errorf("an own agent on an own computer: %q", code)
	}
	// A turn that began without credits, or a key of the API, never goes below zero.
	for _, turn := range []string{billedTurn(t, store, ws, false), ""} {
		if _, adm := l.ReserveModel(ctx, ws, "u1", turn, uuid.NewString(), 1000, 1); adm.Allowed || adm.Code != billing.CodeOutOfCredits {
			t.Errorf("turn %q: %+v", turn, adm)
		}
	}
	topUp(t, l, ws, 20*usd)
	if code := pauseCode(t, l, ws, "u1", billing.Billed{Official: true, Cloud: true}); code != "" {
		t.Errorf("after the top-up: %s", code)
	}
}

// Calls of many people at once, on two servers: nobody passes their own cap, and all together not the one of the workspace.
func TestCapsUnderParallelStarts(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	ws := newWorkspace(t, store)
	servers := []*billing.Ledger{newLedger(store, billing.Options{}), newLedger(store, billing.Options{})}
	l := servers[0]
	topUp(t, l, ws, 100*usd)
	amount := func(n int64) *billing.CapChange { return &billing.CapChange{Micros: &n} }
	if err := l.SetCaps(ctx, ws, amount(5*usd), amount(2*usd), billing.Actor{}); err != nil {
		t.Fatal(err)
	}
	if err := l.SetMemberCap(ctx, ws, "u3", amount(3*usd), billing.Actor{}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Go(func() {
			srv, user := servers[i%2], []string{"u1", "u2", "u3", "u4"}[i%4]
			h, adm := srv.ReserveModel(ctx, ws, user, "", uuid.NewString(), usd/2, usd/2)
			if !adm.Allowed {
				if adm.Code != billing.CodeMemberCap && adm.Code != billing.CodeOrganizationCap && adm.Code != billing.CodeRateLimited {
					t.Errorf("%s: %+v", user, adm)
				}
				return
			}
			if _, err := srv.SettleModel(ctx, h.ID, billing.ModelUsage{WorkspaceID: ws, UserID: user, ModelKey: "m", CostMicros: usd / 2}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	caps, err := l.Caps(ctx, ws)
	if err != nil {
		t.Fatal(err)
	}
	if caps.OrganizationSpent > 5*usd || caps.OrganizationSpent == 0 || 100*usd-account(t, l, ws).BalanceMicros != caps.OrganizationSpent {
		t.Errorf("the workspace spent %d of 5 USD, balance %d", caps.OrganizationSpent, account(t, l, ws).BalanceMicros)
	}
	for user, most := range map[string]int64{"u1": 2 * usd, "u2": 2 * usd, "u3": 3 * usd, "u4": 2 * usd} {
		if caps.Spent[user] > most {
			t.Errorf("%s spent %d of %d", user, caps.Spent[user], most)
		}
	}
	// One after the other, every person stops at a cap, and says which.
	for _, user := range []string{"u1", "u3"} {
		var last billing.Admission
		for range 10 {
			h, adm := l.ReserveModel(ctx, ws, user, "", uuid.NewString(), usd/2, usd/2)
			if last = adm; !adm.Allowed {
				break
			}
			if _, err := l.SettleModel(ctx, h.ID, billing.ModelUsage{WorkspaceID: ws, UserID: user, ModelKey: "m", CostMicros: usd / 2}); err != nil {
				t.Fatal(err)
			}
		}
		if last.Allowed || last.Code != billing.CodeMemberCap && last.Code != billing.CodeOrganizationCap || last.Message == "" {
			t.Errorf("%s at the end: %+v", user, last)
		}
		if code := pauseCode(t, l, ws, user, billing.Billed{Official: true}); code != last.Code {
			t.Errorf("%s waits because of %q, the call said %q", user, code, last.Code)
		}
	}
	// Both raised: work goes on.
	if err := l.SetCaps(ctx, ws, &billing.CapChange{}, &billing.CapChange{}, billing.Actor{}); err != nil {
		t.Fatal(err)
	}
	if code := pauseCode(t, l, ws, "u1", billing.Billed{Official: true, Cloud: true}); code != "" {
		t.Errorf("without caps: %s", code)
	}
}

// What a plan includes is used first and counts apart from a balance below zero, and included minutes count for no cap.
func TestIncludedPartAndCaps(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	ws := newWorkspace(t, store)
	l := newLedger(store, billing.Options{})
	if _, err := l.ChangePlan(ctx, ws, billing.PlanLite, billing.Actor{}); err != nil {
		t.Fatal(err)
	}
	exec(t, store, `UPDATE billing_accounts SET balance_micros = -1500000 WHERE workspace_id = $1`, ws)
	if code := pauseCode(t, l, ws, "u1", billing.Billed{Official: true, Cloud: true}); code != "" {
		t.Errorf("a new period after a debt: %s", code)
	}
	nothing := int64(0)
	if err := l.SetCaps(ctx, ws, nil, &billing.CapChange{Micros: &nothing}, billing.Actor{}); err != nil {
		t.Fatal(err)
	}
	if code := pauseCode(t, l, ws, "u1", billing.Billed{Cloud: true}); code != "" {
		t.Errorf("included minutes with a cap of 0: %s", code)
	}
	if code := pauseCode(t, l, ws, "u1", billing.Billed{Official: true}); code != billing.CodeMemberCap {
		t.Errorf("a model with a cap of 0: %q", code)
	}
	if err := l.SetMemberCap(ctx, ws, "u1", &billing.CapChange{}, billing.Actor{}); err != nil { // none for them
		t.Fatal(err)
	}
	if code := pauseCode(t, l, ws, "u1", billing.Billed{Official: true}); code != "" {
		t.Errorf("an exception without a cap: %s", code)
	}
}

// A server that doesn't bill, also one with a default plan, has no plan limit, no cap and no check of money.
func TestNothingAppliesWithoutBilling(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	for _, plan := range []string{"", billing.PlanLite, billing.PlanMax} {
		ws := newWorkspace(t, store)
		l := newLedger(store, billing.Options{NotEnforced: true, DefaultPlan: plan})
		nothing := int64(0)
		if err := l.SetCaps(ctx, ws, &billing.CapChange{Micros: &nothing}, &billing.CapChange{Micros: &nothing}, billing.Actor{}); err != nil { // from when it billed
			t.Fatal(err)
		}
		exec(t, store, `INSERT INTO billing_accounts (workspace_id, period_start, period_end) VALUES ($1, NOW(), NOW() + INTERVAL '1 month') ON CONFLICT DO NOTHING`, ws)
		exec(t, store, `UPDATE billing_accounts SET balance_micros = -50000000, machine_minutes_used = 999999999, model_micros_used = 999999999999 WHERE workspace_id = $1`, ws)
		if code := pauseCode(t, l, ws, "u1", billing.Billed{Official: true, Cloud: true}); code != "" {
			t.Errorf("plan %q: work waits (%s)", plan, code)
		}
		cloud := billing.NewCloudBilling(l)
		if ok, code, _ := cloud.AdmitSandbox(ctx, ws, "u1"); !ok || cloud.PlansApply() {
			t.Errorf("plan %q: sandbox %v %s, plans apply %v", plan, ok, code, cloud.PlansApply())
		}
		if _, enforced, err := l.PlanOf(ctx, ws); enforced || err != nil {
			t.Errorf("plan %q: its limits hold, %v", plan, err)
		}
		if _, adm := l.ReserveModel(ctx, ws, "u1", "", uuid.NewString(), 5*usd, 5*usd); !adm.Allowed {
			t.Errorf("plan %q: a model call: %+v", plan, adm)
		}
		if adm := l.AdmitMachine(ctx, ws, "large", 1000); !adm.Allowed {
			t.Errorf("plan %q: a machine: %+v", plan, adm)
		}
	}
}

// The first plan that has a size, for the text of a refusal.
func TestPlanWithSize(t *testing.T) {
	c := billing.NewCloudBilling(newLedger(openTestDB(t), billing.Options{}))
	for _, tc := range []struct {
		vcpu, gb int
		want     string
	}{{2, 8, "Free"}, {4, 8, "Lite"}, {4, 16, "Lite"}, {8, 32, "Pro"}, {8, 64, "Max"}, {16, 128, "Enterprise"}} {
		if got := c.PlanWithSize(context.Background(), tc.vcpu, tc.gb<<10); got != tc.want {
			t.Errorf("%d vCPU, %d GB: %q, want %q", tc.vcpu, tc.gb, got, tc.want)
		}
	}
}

// A turn that may go to the floor settles first and takes the balance below zero. What other calls hold is still paid.
func TestHeldMoneyIsPaidInAnyOrder(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	for _, turnFirst := range []bool{true, false} {
		ws := newWorkspace(t, store)
		l := newLedger(store, billing.Options{})
		topUp(t, l, ws, 10*usd)
		turn := billedTurn(t, store, ws, true)
		reserve := func(turn string, micros int64) string {
			t.Helper()
			h, adm := l.ReserveModel(ctx, ws, "u1", turn, uuid.NewString(), micros, micros)
			if !adm.Allowed {
				t.Fatalf("%d for turn %q: %+v", micros, turn, adm)
			}
			return h.ID
		}
		var paid int64
		settle := func(id string, micros int64) {
			t.Helper()
			got, err := l.SettleModel(ctx, id, billing.ModelUsage{WorkspaceID: ws, UserID: "u1", ModelKey: "m", CostMicros: micros})
			if err != nil {
				t.Fatal(err)
			}
			paid += got
		}
		var calls []string
		for range 10 {
			calls = append(calls, reserve("", usd))
		}
		if _, adm := l.ReserveModel(ctx, ws, "u1", "", uuid.NewString(), usd, usd); adm.Allowed {
			t.Error("a call without a turn starts below zero")
		}
		deep := reserve(turn, 10*usd)
		if turnFirst {
			settle(deep, 10*usd)
		}
		for _, id := range calls {
			settle(id, usd)
		}
		if !turnFirst {
			settle(deep, 10*usd)
		}
		if got := account(t, l, ws).BalanceMicros; paid != 20*usd || got != billing.DefaultFloorMicros {
			t.Errorf("turn first %v: %d of 20 USD paid, balance %d USD", turnFirst, paid/usd, got/usd)
		}
	}
}

// Sandbox time that passes a cap by as much as the floor stops the turn that runs, like a model call.
func TestCloudStopsFarOverACap(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	ws := newWorkspace(t, store)
	l := newLedger(store, billing.Options{})
	topUp(t, l, ws, 100*usd)
	one := int64(usd)
	if err := l.SetMemberCap(ctx, ws, "u1", &billing.CapChange{Micros: &one}, billing.Actor{}); err != nil {
		t.Fatal(err)
	}
	c := billing.NewCloudBilling(l)
	for i, want := range []struct {
		micros  int64
		why     string
		atFloor bool
	}{{usd / 2, "", false}, {usd / 2, billing.CodeMemberCap, false}, {9 * usd, billing.CodeMemberCap, false}, {usd, billing.CodeMemberCap, true}} {
		if err := c.RecordSandboxUsage(ctx, sandbox.SandboxUsage{WorkspaceID: ws, OwnerUserID: "u1", SandboxID: "sbx_cap", Seconds: 60, VCPU: 1, MemoryMB: 4096, Micros: want.micros, IdempotencyKey: uuid.NewString()}); err != nil {
			t.Fatal(err)
		}
		if why, atFloor, err := c.Stopped(ctx, ws, "u1"); err != nil || why != want.why || atFloor != want.atFloor {
			t.Errorf("step %d: stopped for %q, at the floor %v, %v; want %+v", i, why, atFloor, err, want)
		}
	}
}
