package billing_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Free Cloud time is per person and month, however many workspaces they make, and comes before anything they paid for.
func TestFreeCloudTimePerPerson(t *testing.T) {
	store, ctx := openTestDB(t), context.Background()
	user := "usr-free-" + newWorkspace(t, store)
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_free_use WHERE user_id = $1`, user)
	})
	clk := newClock(time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC))
	l := newLedger(store, billing.Options{Now: clk.Now})
	cb := billing.NewCloudBilling(l)
	first, second := newWorkspace(t, store), newWorkspace(t, store)
	admit := func(ws, user string) (bool, string) {
		t.Helper()
		ok, code, msg := cb.AdmitSandbox(ctx, ws, user)
		if !ok && code != protocol.CloudErrOutOfCredits {
			t.Fatalf("%s: %s", code, msg)
		}
		return ok, msg
	}
	run := func(ws, sbx string, seconds int64) { // 4 units
		t.Helper()
		clk.Add(time.Duration(seconds) * time.Second)
		u := sandboxWindow(ws, sbx, clk.Now(), seconds, 5_000)
		u.OwnerUserID = user
		for range 2 { // the same window again counts once
			if err := cb.RecordSandboxUsage(ctx, u); err != nil {
				t.Fatal(err)
			}
		}
	}
	if ok, _ := admit(first, user); ok {
		t.Fatal("free without the setting")
	}
	l.SetCloudFree(10)
	if ok, _ := admit(first, ""); ok {
		t.Fatal("free time for nobody")
	}
	if ok, msg := admit(first, user); !ok {
		t.Fatal(msg)
	}
	run(first, "sbx_1"+user, 90) // 6 of 10 minutes
	if free, err := l.CloudFree(ctx, user); err != nil || free.Left != 4 || free.Minutes != 10 || !free.ResetsAt.Equal(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("%+v %v", free, err)
	}
	if ok, msg := admit(second, user); !ok {
		t.Fatalf("their other workspace: %s", msg)
	}
	run(second, "sbx_2"+user, 90) // 4 are left, 2 are over
	for _, ws := range []string{first, second, newWorkspace(t, store)} {
		if ok, msg := admit(ws, user); ok || !strings.Contains(msg, "until Jan 1") {
			t.Errorf("used up, but %v %q", ok, msg)
		}
	}
	if ok, _ := admit(first, "usr-somebody-else"); !ok {
		t.Error("somebody else pays for it")
	}
	if a := account(t, l, first); a.BalanceMicros != 0 || a.MachineMinutesUsed != 0 {
		t.Errorf("free time was charged: %+v", a)
	}
	// What they paid for comes after it.
	if _, err := l.ChangePlan(ctx, second, billing.PlanLite, billing.Actor{Kind: "user", ID: "admin"}); err != nil {
		t.Fatal(err)
	}
	if ok, msg := admit(second, user); !ok {
		t.Fatal(msg)
	}
	before := account(t, l, second).MachineMinutesUsed
	run(second, "sbx_3"+user, 60)
	if a := account(t, l, second); a.MachineMinutesUsed != before+4 {
		t.Errorf("the plan paid %d minutes, want 4", a.MachineMinutesUsed-before)
	}
	// Only free time pays for the first workspace, a plan for the second.
	for ws, want := range map[string]bool{first: true, second: false} {
		if free, err := cb.OnFreeTime(ctx, ws); err != nil || free != want {
			t.Errorf("only free time for %s: %v %v, want %v", ws, free, err, want)
		}
	}
	if free, err := billing.NewCloudBilling(nil).OnFreeTime(ctx, first); err != nil || free {
		t.Errorf("without a ledger: %v %v", free, err)
	}
	clk.Add(10 * 24 * time.Hour)
	if ok, msg := admit(first, user); !ok {
		t.Errorf("a new month: %s", msg)
	}
}
