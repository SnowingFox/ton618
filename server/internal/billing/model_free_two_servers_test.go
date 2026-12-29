package billing_test

import (
	"github.com/SnowingFox/ton618/server/internal/billing"
	"testing"
	"time"
)

func TestFreeModelsOnTwoServersWithTheirOwnPools(t *testing.T) {
	ctx := t.Context()
	m := billing.ModelFreeLimits{PersonMicros: 100_000, ServiceMicros: 250_000, Calls: 4, CallsPerMinute: 20, MaxOutputTokens: 16_000}
	r := newFreeRig(t, m)
	other := newLedger(openTestDB(t), billing.Options{Now: r.clk.Now})
	other.SetModelFree(m)
	u := r.user("two-servers@example.com")
	ws := newWorkspace(t, r.store)
	if _, err := other.TopUp(ctx, ws, 200_000, "", billing.Actor{}, ""); err != nil {
		t.Fatal(err)
	}
	h, code := r.reserve(r.ws, u, "two-servers-A", 100_000, 1)
	if code != "" || h.FreeMicros != 100_000 {
		t.Fatalf("first reserve %+v %s", h, code)
	}
	b, adm := other.ReserveModel(ctx, ws, u, "", "two-servers-B", 150_000, 1)
	if !adm.Allowed || b.FreeMicros != 0 || b.Micros != 150_000 {
		t.Fatalf("second reserve %+v %+v", b, adm)
	}
	both := func(fn func(l *billing.Ledger) (int64, error)) int64 {
		t.Helper()
		type result struct {
			amount int64
			err    error
		}
		ch := make(chan result, 2)
		start := make(chan struct{})
		for _, l := range []*billing.Ledger{r.l, other} {
			go func() { <-start; v, err := fn(l); ch <- result{v, err} }()
		}
		close(start)
		a, b := <-ch, <-ch
		if a.err != nil || b.err != nil {
			t.Fatalf("servers: %v, %v", a.err, b.err)
		}
		return a.amount + b.amount
	}
	both(func(l *billing.Ledger) (int64, error) { return 0, l.ReleaseModel(ctx, r.ws, h.ID) })
	mine, used := r.left(u)
	if mine != 100_000 || used != 0 {
		t.Fatalf("released twice: %d %d", mine, used)
	}
	charged := both(func(l *billing.Ledger) (int64, error) {
		return l.SettleModel(ctx, b.ID, billing.ModelUsage{WorkspaceID: ws, UserID: u, CostMicros: 130_000, InputTokens: 10})
	})
	mine, used = r.left(u)
	balance := account(t, r.l, ws).BalanceMicros
	t.Logf("after concurrent release + settlement: free left=%d used=%d charged=%d balance=%d", mine, used, charged, balance)
	if mine != 0 || used != 130_000 || charged != 30_000 || balance != 170_000 {
		t.Fatal("refund or duplicate settlement")
	}
}

func TestFreeModelsMonthCrashAndDeletion(t *testing.T) {
	ctx := t.Context()
	m := billing.ModelFreeLimits{PersonMicros: 100_000, ServiceMicros: 250_000, Calls: 4, CallsPerMinute: 20, MaxOutputTokens: 16_000}
	r := newFreeRig(t, m)
	u := r.user("clock@example.com")
	gone := newWorkspace(t, r.store)
	first := r.clk.Now()
	month := time.Date(first.Year(), first.Month(), 1, 0, 0, 0, 0, time.UTC)
	boundary := month.AddDate(0, 1, 0)
	r.clk.Add(boundary.Sub(first) - billing.HoldTTL - 2*time.Minute)
	lost, code := r.reserve(gone, u, "two-servers-gone", 40_000, 1)
	if code != "" || lost.FreeMicros != 40_000 {
		t.Fatalf("lost hold %+v %s", lost, code)
	}
	if _, err := r.store.Pool().Exec(ctx, "DELETE FROM workspaces WHERE id=$1", gone); err != nil {
		t.Fatal(err)
	}
	r.clk.Add(billing.HoldTTL + time.Minute)
	other := newLedger(openTestDB(t), billing.Options{Now: r.clk.Now})
	other.SetModelFree(m)
	h, adm := other.ReserveModel(ctx, r.ws, u, "", "two-servers-old", 90_000, 1)
	if !adm.Allowed || h.FreeMicros != 90_000 {
		t.Fatalf("crash hold %+v %+v", h, adm)
	}
	r.clk.Add(2 * time.Minute)
	next, c := r.reserve(r.ws, u, "two-servers-new", 100_000, 1)
	if c != "" || next.FreeMicros != 100_000 {
		t.Fatalf("new month %+v %s", next, c)
	}
	r.settle(r.ws, u, next.ID, 75_000)
	r.settle(r.ws, u, h.ID, 25_000)
	old, all, held, err := r.store.ModelFreeUsed(ctx, u, "", month, r.clk.Now())
	if err != nil {
		t.Fatal(err)
	}
	left, used := r.left(u)
	t.Logf("old: person=%d service=%d held=%d, new: left=%d used=%d", old, all, held, left, used)
	if old != 25_000 || all != 65_000 || held != 0 || left != 25_000 || used != 75_000 {
		t.Error("misapplied hold or month")
	}
}
