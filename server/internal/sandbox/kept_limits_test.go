package sandbox_test

import (
	"context"
	"errors"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// startOther starts a sandbox for another thread of the workspace.
func (e *env) startOther(title string) (*sandbox.Started, error) {
	e.t.Helper()
	th, err := e.store.CreateThread(context.Background(), protocol.Thread{WorkspaceID: e.ws, Title: title, Harness: protocol.HarnessClaudeCode})
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _ = e.store.DeleteThread(context.Background(), th.ID) })
	return e.svc.Ensure(context.Background(), sandbox.StartRequest{WorkspaceID: e.ws, ThreadID: th.ID, TurnID: "t-" + title})
}

// At the limit a new sandbox is refused with a message that says what to do. No kept one is deleted for it, a
// kept one still wakes up, and ending one makes room.
func TestKeptLimitRefusesNewSandboxes(t *testing.T) {
	ctx := context.Background()
	for name, limit := range map[string]func(*sandbox.Config){
		"per workspace": func(c *sandbox.Config) { c.MaxKept = 2 },
		"per service":   func(c *sandbox.Config) { c.MaxKeptService = 2 },
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, func(c *sandbox.Config) { longLived(c); limit(c) }, "a")
			var kept []string
			for _, title := range []string{"one", "two"} {
				st, err := e.startOther(title)
				if err != nil {
					t.Fatal(err)
				}
				r := e.use(st)
				if _, err := e.svc.Pause(ctx, r.ID, person, "user"); err != nil {
					t.Fatal(err)
				}
				kept = append(kept, r.ID)
			}
			_, err := e.ensure()
			var ge *sandbox.GateError
			code, cause := protocol.CloudErrKeptLimitReached, sandbox.ErrKeptLimit
			if name == "per service" { // the person can do nothing about that one
				code, cause = protocol.CloudErrFull, sandbox.ErrCloudFull
			}
			if !errors.As(err, &ge) || ge.Code != code || !errors.Is(err, cause) {
				t.Fatalf("a third sandbox = %v", err)
			}
			for _, id := range kept {
				r := e.get(id)
				if r.State != protocol.CloudSandboxPaused || e.drivers[r.ServiceID].State(r.ProviderRef) != sandbox.ProviderPaused {
					t.Fatalf("a kept sandbox was touched: %s", r.State)
				}
			}
			if _, err := e.svc.Resume(ctx, kept[0], person); err != nil {
				t.Fatalf("waking a kept one at the limit: %v", err)
			}
			if _, err := e.svc.Kill(ctx, kept[1], seenNow(t, e.store, kept[1]), person, protocol.CloudEndRequest); err != nil {
				t.Fatal(err)
			}
			if _, err := e.ensure(); err != nil {
				t.Fatalf("after one was ended: %v", err)
			}
		})
	}
}

// At its date no new turn starts on a sandbox: the turn gets a fresh one. A turn that already runs may finish.
func TestNoNewTurnAfterTheDate(t *testing.T) {
	ctx := context.Background()
	e, d, r := newUsedEnv(t, sandbox.IdlePause, fixedSaver{})
	// A failed save has fixed the date, so the end of the running turn doesn't move it.
	e.svc.NotePush(ctx, r.ID, r.UseCount, "ton/x", []string{".env"}, false, sandbox.SecretsInCommits([]string{".env"}))
	e.warned(r.ID)
	past := func() {
		e.setDate(r.ID, "-1 minute")
	}
	if _, err := e.svc.Pause(ctx, r.ID, person, "user"); err != nil {
		t.Fatal(err)
	}
	st, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	release, err := e.svc.HoldChecked(ctx, st, "running", "")
	if err != nil {
		t.Fatal(err)
	}
	past()
	e.svc.Reconcile(ctx)
	if got := e.get(r.ID); got.State != protocol.CloudSandboxRunning {
		t.Fatalf("a running turn lost its sandbox at the date: %s", got.State)
	}
	release(ctx)
	fresh, err := e.ensure()
	if err != nil || fresh.Row.ID == r.ID {
		t.Fatalf("a turn after the date = %+v, %v, want a fresh sandbox", fresh, err)
	}
	if got := e.get(r.ID); got.State != protocol.CloudSandboxKilled || got.EndReason != protocol.CloudEndRetention || d.State(r.ProviderRef) != "" {
		t.Fatalf("the old one = %s (%s), provider %q", got.State, got.EndReason, d.State(r.ProviderRef))
	}
}

// A disk that is kept although its row has ended takes a place like any other.
func TestLeftoversCountAgainstTheLimits(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, func(c *sandbox.Config) { longLived(c); c.MaxKept = 1; c.MaxKeptService = 1 }, "a")
	st, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	r := e.use(st)
	if _, err = e.svc.Pause(ctx, r.ID, person, "manual"); err != nil {
		t.Fatal(err)
	}
	// The same legacy row as TestRowsOfAnOlderServerKeepTheirDisk.
	e.sql("UPDATE cloud_sandboxes SET use_count=0,state='killed' WHERE id=$1", r.ID)
	e.sql("UPDATE cloud_sandboxes SET use_count=1 WHERE id=$1", r.ID)
	e.svc.Reconcile(ctx)
	e.svc.Reconcile(ctx)
	d := e.drivers[r.ServiceID]
	if d.State(r.ProviderRef) != sandbox.ProviderPaused {
		t.Fatal("missing preserved disk")
	}
	if _, err = e.startOther("another"); err == nil {
		t.Errorf("service and workspace kept limit 1, provider has %d disks after admission", len(d.Refs()))
	}
}
