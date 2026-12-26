package billing_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// What a person's own sandboxes used in a range (TON-431), from what the ledger really wrote. Others run some as well.
func TestSandboxUsage(t *testing.T) {
	store, ctx := openTestDB(t), context.Background()
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	noon := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	clk := newClock(noon)
	l := newLedger(store, billing.Options{Now: clk.Now})
	cb := billing.NewCloudBilling(l)
	if err := store.SeedLocalDefaults(ctx); err != nil { // threads need a target
		t.Fatal(err)
	}
	ws := newWorkspace(t, store)
	user, other := "usr-usage-"+ws, "usr-other-"+ws
	for _, id := range []string{user, other} {
		if _, err := store.Pool().Exec(ctx, `INSERT INTO users (id, workspace_id, email, name) VALUES ($1, $2, $1 || '@example.invalid', $1)`, id, ws); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM users WHERE id = ANY($1)`, []string{user, other})
	})
	thread := func(title, owner, visibility string) protocol.Thread {
		t.Helper()
		th, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: ws, Title: title, Harness: protocol.HarnessCodex, CreatedByUserID: owner, Visibility: visibility})
		if err != nil {
			t.Fatal(err)
		}
		return th
	}
	mine, theirs, closed := thread("mine", user, "workspace"), thread("theirs", other, "workspace"), thread("closed", other, "private")
	sandboxOf := func(box, owner, kind, threadID string, at time.Time) {
		t.Helper()
		if _, err := store.Pool().Exec(ctx, `INSERT INTO cloud_sandboxes (id, request_id, workspace_id, owner_user_id, kind, thread_id, state, requested_at)
			VALUES ($1, 'req_' || $1, $2, $3, $4, $5, 'killed', $6)`, box+ws, ws, owner, kind, threadID, at); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Pool().Exec(ctx, `INSERT INTO cloud_sandbox_events (sandbox_id, workspace_id, type, at) VALUES ($1, $2, 'created', $3)`, box+ws, ws, at); err != nil {
			t.Fatal(err)
		}
	}
	// run meters a sandbox once a minute, like the server.
	run := func(box, threadID string, vcpu, mb int, from time.Time, minutes int) {
		t.Helper()
		for i := range minutes {
			start := from.Add(time.Duration(i) * time.Minute)
			clk.Set(start.Add(time.Minute))
			if err := cb.RecordSandboxUsage(ctx, sandbox.SandboxUsage{WorkspaceID: ws, SandboxID: box + ws, ThreadID: threadID, Seconds: 60, VCPU: vcpu, MemoryMB: mb, Micros: 100,
				From: start, To: start.Add(time.Minute), IdempotencyKey: fmt.Sprintf("%s:%s:%d", ws, box, start.Unix())}); err != nil {
				t.Fatal(err)
			}
		}
	}
	for box, of := range map[string]struct{ owner, kind, thread string }{"a": {user, "thread", mine.ID}, "b": {user, "thread", closed.ID}, "c": {user, "thread", mine.ID},
		"d": {user, "thread", mine.ID}, "x": {other, "thread", theirs.ID}, "y": {"", "prebuild", ""}} {
		sandboxOf(box, of.owner, of.kind, of.thread, noon)
	}
	run("a", mine.ID, 2, 4096, noon, 10)                                // 12:00 to 12:10
	run("b", closed.ID, 4, 8192, noon.Add(5*time.Minute), 10)           // 12:05 to 12:15, both for 5 minutes
	run("c", mine.ID, 2, 4096, noon.Add(12*time.Minute), 2)             // 12:12 to 12:14
	run("d", mine.ID, 2, 4096, noon.Add(4*time.Hour+30*time.Minute), 5) // 00:30 of the next day in Shanghai
	run("x", theirs.ID, 8, 16384, noon, 7)                              // somebody else's
	run("y", "", 8, 16384, noon, 3)                                     // a snapshot build, nobody's
	// The reader may open these two; the thread of sandbox b was taken from them.
	open := map[string]billing.ReportThread{mine.ID: {Code: mine.Code, Title: "mine", ProjectID: "prj", ShowsCost: true}, theirs.ID: {Code: theirs.Code, Title: "theirs", ShowsCost: true}}
	threads := func(context.Context, []string) (map[string]billing.ReportThread, error) { return open, nil }
	q := billing.SummaryQuery{From: noon.Add(-24 * time.Hour), To: noon.Add(24 * time.Hour), Location: shanghai, ViewerUserID: user, Threads: threads}
	if out, err := l.SandboxUsage(ctx, ws, q); err != nil || out != nil {
		t.Fatalf("Cloud is off for them: %+v, %v", out, err)
	}
	l.SetCloudEnabled(func(string) bool { return true })
	for what, nobody := range map[string]billing.SummaryQuery{"no person": {Threads: threads}, "a person who doesn't read it themselves": {ViewerUserID: user}} {
		if out, err := l.SandboxUsage(ctx, ws, nobody); err != nil || out != nil {
			t.Errorf("%s: %+v, %v", what, out, err)
		}
	}
	out, err := l.SandboxUsage(ctx, ws, q)
	if err != nil {
		t.Fatal(err)
	}
	if out.Started != 4 {
		t.Errorf("%d started, want 4", out.Started)
	}
	if out.Seconds != 27*60 || out.UnitSeconds != (17*2+10*4)*60 || out.Micros != 2700 || out.PeakMemoryMB != 12288 || out.FreeUnitSeconds+out.PlanUnitSeconds+out.PaidUnitSeconds != out.UnitSeconds {
		t.Errorf("totals %+v", out)
	}
	if want := []protocol.CloudUsageOfDay{{Date: "2026-12-19"}, {Date: "2026-12-20", Seconds: 22 * 60, Sandboxes: 3}, {Date: "2026-12-21", Seconds: 5 * 60, Sandboxes: 1}}; fmt.Sprint(out.Days) != fmt.Sprint(want) {
		t.Errorf("days %+v", out.Days)
	}
	if want := []protocol.CloudUsageOfSize{{VCPU: 2, MemoryMB: 4096, Seconds: 17 * 60, Sandboxes: 3}, {VCPU: 4, MemoryMB: 8192, Seconds: 10 * 60, Sandboxes: 1}}; fmt.Sprint(out.Sizes) != fmt.Sprint(want) {
		t.Errorf("sizes %+v", out.Sizes)
	}
	// A thread that they can't open any more counts, without its name or its sandbox.
	if want := []protocol.CloudUsageOfThread{{ThreadID: mine.ID, ThreadCode: mine.Code, ThreadTitle: "mine", ProjectID: "prj", Seconds: 17 * 60, UnitSeconds: 34 * 60, Sandboxes: 3, Micros: 1700, LastSandboxID: "d" + ws},
		{Seconds: 600, UnitSeconds: 2400, Sandboxes: 1, Micros: 1000}}; fmt.Sprint(out.Threads) != fmt.Sprint(want) {
		t.Errorf("threads %+v", out.Threads)
	}
	if len(out.Memory) != 100 || out.Memory[0].UsedMB != 0 || out.Memory[99].UsedMB != 0 {
		t.Errorf("memory over time: %d points, %+v", len(out.Memory), out.Memory)
	}
	// Five minutes, one sandbox in the middle of its run: it was there from the first point on.
	short, err := l.SandboxUsage(ctx, ws, billing.SummaryQuery{From: noon.Add(2 * time.Minute), To: noon.Add(5 * time.Minute), ViewerUserID: user, Threads: threads})
	if err != nil || short.PeakMemoryMB != 4096 || short.Memory[50].UsedMB != 4096 || len(short.Days) != 1 {
		t.Errorf("a short range: %+v, %v", short, err)
	}
	if none, err := l.SandboxUsage(ctx, ws, billing.SummaryQuery{From: noon.Add(-48 * time.Hour), To: noon.Add(-47 * time.Hour), ViewerUserID: user, Threads: threads}); err != nil || none.Seconds != 0 || none.Memory == nil || none.Threads == nil || none.Sizes == nil {
		t.Errorf("nothing ran: %+v, %v", none, err)
	}
}
