package sandbox_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// noRoom is a refusal of a provider that works but has no room.
func noRoom(op, reason string, status int) error {
	return &sandbox.ProviderError{Op: op, Status: status, Message: "no room", Kind: sandbox.ErrNoRoom, Reason: reason}
}

func gateCode(err error) string {
	var ge *sandbox.GateError
	if errors.As(err, &ge) {
		return ge.Code
	}
	return ""
}

// A provider without room is not down (TH-2784): after any number of such refusals the service is healthy and a kept
// sandbox can be woken, paused and saved.
func TestNoRoomIsNoOutage(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, func(c *sandbox.Config) { longLived(c); c.CircuitAfter = 1 }, "a")
	st, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	r, d := e.use(st), e.drivers[st.Row.ServiceID]
	for range 3 {
		d.FailNext("pause", noRoom("pause", "count", 503))
		if _, err := e.svc.Pause(ctx, r.ID, person, "user"); !errors.Is(err, sandbox.ErrNoRoom) {
			t.Fatalf("a refused pause = %v", err)
		}
	}
	if _, err := e.svc.Pause(ctx, r.ID, person, "user"); err != nil {
		t.Fatal(err)
	}
	for i, reason := range []string{"disk", "memory", "count"} {
		d.FailNext("create", noRoom("create", reason, []int{503, 503, 429}[i]))
		if _, err := e.startOther("full-" + reason); err == nil {
			t.Fatalf("%s: started", reason)
		}
	}
	d.FailNext("connect", noRoom("resume", "disk", 503))
	if _, err := e.ensure(); gateCode(err) != protocol.CloudErrFull {
		t.Fatalf("a refused wake = %v", err)
	}
	svc, err := e.store.GetCloudService(ctx, r.ServiceID)
	if err != nil || svc.CircuitOpenUntil != nil || svc.ConsecutiveFailures != 0 {
		t.Fatalf("the service counts as down: %d failures, closed until %v, %v", svc.ConsecutiveFailures, svc.CircuitOpenUntil, err)
	}
	if got := e.get(r.ID); got.State != protocol.CloudSandboxPaused || got.Unavailable {
		t.Fatalf("the kept one: %s, unavailable %v", got.State, got.Unavailable)
	}
	if st, err := e.ensure(); err != nil || st.Row.ID != r.ID {
		t.Fatalf("waking it = %+v, %v", st, err)
	}
}

// New sandboxes need 30% free disk at the provider, waking a kept one only 5%.
func TestDiskFloors(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		free         float64
		create, wake bool
	}{"31%": {31, true, true}, "29%": {29, false, true}, "6%": {6, false, true}, "4%": {4, false, false}} {
		t.Run(name, func(t *testing.T) {
			e, _, r := newUsedEnv(t, sandbox.IdlePause, fixedSaver{})
			if _, err := e.svc.Pause(ctx, r.ID, person, "user"); err != nil {
				t.Fatal(err)
			}
			svc, hook := e.sweeper(e.store)
			hook.diskFree = &tc.free
			svc.HealthCheckAll(ctx)
			e.svc = svc
			if _, err := e.startOther("new"); (err == nil) != tc.create || (err != nil && gateCode(err) != protocol.CloudErrFull) {
				t.Errorf("a new one = %v, want allowed %v", err, tc.create)
			}
			if _, err := svc.Resume(ctx, r.ID, person); (err == nil) != tc.wake || (err != nil && gateCode(err) != protocol.CloudErrFull) {
				t.Errorf("a wake = %v, want allowed %v", err, tc.wake)
			}
			if got := e.get(r.ID); !tc.wake && got.State != protocol.CloudSandboxPaused {
				t.Errorf("after a refused wake: %s", got.State)
			}
		})
	}
}

// A service that does not confirm that it keeps paused sandboxes gets nobody's work, also as the second choice.
func TestNoWorkForAServiceThatDeletes(t *testing.T) {
	e := newEnv(t, longLived, "a")
	svc, hook := e.sweeper(e.store)
	hook.deletes = true
	e.svc = svc
	if _, err := e.ensure(); !errors.Is(err, sandbox.ErrServiceDeletes) || len(hook.Refs()) != 0 {
		t.Fatalf("start = %v, the provider has %v", err, hook.Refs())
	}
	hook.deletes = false // it says so a moment later: no restart and no health pass is needed
	if _, err := e.ensure(); err != nil {
		t.Fatal(err)
	}
}

// The limit per person counts over all workspaces, and says what to do. A snapshot build is nobody's.
func TestLimitPerPerson(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, func(c *sandbox.Config) { longLived(c); c.MaxKeptPerson = 2 }, "a")
	start := func(owner, title string) (*sandbox.Started, error) {
		th, err := e.store.CreateThread(ctx, protocol.Thread{WorkspaceID: e.ws, Title: title, Harness: protocol.HarnessClaudeCode})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = e.store.Pool().Exec(context.Background(), `DELETE FROM threads WHERE id = $1`, th.ID) })
		return e.svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: e.ws, OwnerUserID: owner, ThreadID: th.ID, TurnID: "t-" + title})
	}
	for _, title := range []string{"one", "two"} {
		st, err := start("ada", title)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.svc.Pause(ctx, e.use(st).ID, person, "user"); err != nil {
			t.Fatal(err)
		}
	}
	// The other one is in another workspace.
	e.sql(`UPDATE cloud_sandboxes SET workspace_id = 'elsewhere' WHERE id = (SELECT id FROM cloud_sandboxes WHERE owner_user_id = 'ada' LIMIT 1)`)
	_, err := start("ada", "three")
	if gateCode(err) != protocol.CloudErrKeptLimitReached || err.Error() != sandbox.ErrKeptLimit.Error()+": You have 2 sandboxes. End one to start a new one" {
		t.Fatalf("the third = %v", err)
	}
	if _, err := start("bob", "his first"); err != nil {
		t.Fatalf("somebody else = %v", err)
	}
	if _, err := e.svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: e.ws, OwnerUserID: "ada", TurnID: "build", Kind: protocol.CloudSandboxKindPrebuild}); err != nil {
		t.Fatalf("a snapshot build = %v", err)
	}
}

// A create without an answer keeps its place until the service's list has settled it, also after the next service took
// over. Then either its disk has a row, or the place is free again.
func TestCreateWithoutAnAnswerKeepsItsPlace(t *testing.T) {
	ctx := context.Background()
	lost := &sandbox.ProviderError{Op: "create", Message: "timed out", Kind: sandbox.ErrRetryable}
	for name, made := range map[string]bool{"there is a disk": true, "there is none": false} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, func(c *sandbox.Config) { longLived(c); c.CircuitAfter = 100; c.StuckAfter = 30 * time.Minute }, "a", "b")
			views, _ := e.svc.ServiceViews(ctx)
			first := e.drivers[views[0].ID]
			first.FailNext("create", lost)
			st, err := e.ensure()
			if err != nil || st.Row.ServiceID == views[0].ID {
				t.Fatalf("the next service = %+v, %v", st, err)
			}
			rows, _, err := e.store.ListCloudSandboxes(ctx, db.CloudSandboxFilter{ThreadID: e.thread.ID, Limit: 10})
			if err != nil || len(rows) != 2 {
				t.Fatalf("%d rows, %v, want one for each try", len(rows), err)
			}
			open := rows[1]
			if open.State != protocol.CloudSandboxCreating || !open.Spare || open.ServiceID != views[0].ID {
				t.Fatalf("the first try: %s, spare %v, at %s", open.State, open.Spare, open.ServiceID)
			}
			if made {
				first.Inject("late", map[string]string{"ton618.scope": e.svc.Scope(), "ton618.sandbox": open.ID, "ton618.kind": "thread"})
			}
			passes(e.svc, 3)
			if got := e.get(open.ID); got.State != protocol.CloudSandboxCreating {
				t.Fatalf("settled while the answer may still come: %s", got.State)
			}
			e.sql(`UPDATE cloud_sandboxes SET updated_at = NOW() - INTERVAL '1 hour' WHERE id = $1`, open.ID)
			passes(e.svc, 3)
			got := e.get(open.ID)
			if made && (got.State != protocol.CloudSandboxPaused || got.ProviderRef != "late" || got.UseCount == 0 || first.State("late") != sandbox.ProviderPaused) {
				t.Fatalf("its disk: %s, %q, %d uses, provider %q", got.State, got.ProviderRef, got.UseCount, first.State("late"))
			}
			if !made && got.State != protocol.CloudSandboxFailed {
				t.Fatalf("nothing came of it, and it is %s", got.State)
			}
			if live, err := e.store.GetLiveThreadSandbox(ctx, e.thread.ID); err != nil || live.ID != st.Row.ID {
				t.Fatalf("the thread's sandbox = %+v, %v", live, err)
			}
		})
	}
}

// A connection test was cut off, so its sandbox is left (TH-2662). It gets a row and ends with a permit of its own.
func TestLeftoverOfAConnectionTestEnds(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, longLived, "a")
	views, _ := e.svc.ServiceViews(ctx)
	service := views[0].ID
	d := e.drivers[service]
	d.Inject("probe", map[string]string{"ton618.scope": e.svc.Scope(), "ton618.kind": "test"})
	d.Expire("probe") // the provider pauses it at its timeout, and would keep it for good
	passes(e.svc, 4)
	if got := d.State("probe"); got != "" {
		t.Fatalf("it is still %q", got)
	}
	rows, _, err := e.store.ListCloudSandboxes(ctx, db.CloudSandboxFilter{Kind: "test", ServiceID: service, Limit: 10})
	if err != nil || len(rows) != 1 || rows[0].EndPermit != db.CloudPermitUnused || rows[0].State != protocol.CloudSandboxKilled {
		t.Fatalf("its row = %+v, %v", rows, err)
	}
	t.Cleanup(func() { e.sql(`DELETE FROM cloud_sandboxes WHERE id = $1`, rows[0].ID) })
}

// A create fails, but the service made the sandbox first and keeps it paused with our metadata (TH-2662). Its row gets
// the disk back, so that it counts and is listed, and nothing deletes it.
func TestLeftoverOfAFailedCreateIsListed(t *testing.T) {
	ctx := context.Background()
	for name, cause := range map[string]*sandbox.ProviderError{
		"a clear refusal":   {Op: "create", Status: 503, Kind: sandbox.ErrNoRoom, Message: "off"},
		"nobody can tell":   {Op: "create", Status: 500, Kind: sandbox.ErrRetryable, Message: "docker failed"},
		"an unknown answer": {Op: "create", Status: 422, Message: "?"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, func(c *sandbox.Config) { longLived(c); c.CircuitAfter = 100 }, "a") // the sweep waits while a service counts as down
			views, _ := e.svc.ServiceViews(ctx)
			d := e.drivers[views[0].ID]
			d.FailNext("create", cause, cause, cause)
			if _, err := e.ensure(); err == nil {
				t.Fatal("setup: the create worked")
			}
			rows, _, err := e.store.ListCloudSandboxes(ctx, db.CloudSandboxFilter{ServiceID: views[0].ID, Limit: 10})
			if err != nil || len(rows) == 0 {
				t.Fatalf("setup: %d rows, %v", len(rows), err)
			}
			id := rows[0].ID
			d.Inject("left", map[string]string{"ton618.scope": e.svc.Scope(), "ton618.sandbox": id, "ton618.kind": "thread", "ton618.workspace": e.ws, "ton618.thread": e.thread.ID})
			d.Expire("left")
			e.sql("UPDATE cloud_sandboxes SET requested_at = requested_at - interval '1 day', updated_at = updated_at - interval '1 day' WHERE id = $1", id)
			passes(e.svc, 4)
			got := e.get(id)
			if d.State("left") != sandbox.ProviderPaused || got.ProviderRef != "left" || got.State != protocol.CloudSandboxPaused || !got.Spare {
				t.Errorf("provider %q, row %s %q spare=%v permit=%q", d.State("left"), got.State, got.ProviderRef, got.Spare, got.EndPermit)
			}
		})
	}
}
