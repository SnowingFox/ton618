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

// The idle action "kill" ends only a sandbox that nobody used.
func TestIdleActionKill(t *testing.T) {
	for _, used := range []bool{false, true} {
		e := newEnv(t, func(c *sandbox.Config) { longLived(c); c.IdleAction = sandbox.IdleEnd }, "a")
		st, err := e.ensure()
		if err != nil {
			t.Fatal(err)
		}
		want := protocol.CloudSandboxKilled
		if used {
			e.use(st)
			want = protocol.CloudSandboxPaused
		}
		e.idle(st.Row.ID)
		e.svc.Reconcile(context.Background())
		if r := e.get(st.Row.ID); r.State != want {
			t.Fatalf("used %v: sandbox %s (%s), want %s", used, r.State, r.EndReason, want)
		}
	}
}

// The server dies: the provider pauses the sandbox at its timeout, whatever the idle action is.
func TestMissedHeartbeatWithIdleActionKillPauses(t *testing.T) {
	e := newEnv(t, nil, "a")
	st, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	_ = e.svc.Hold(context.Background(), st, "trn_1", "trn_1")
	e.svc.Stop() // the server died: no more heartbeats
	for _, d := range e.drivers {
		d.Expire(st.Row.ProviderRef)
	}
	time.Sleep(100 * time.Millisecond)
	for _, d := range e.drivers {
		if got := d.State(st.Row.ProviderRef); got != sandbox.ProviderPaused {
			t.Fatalf("the provider has it as %q, want paused", got)
		}
	}
	svc2 := sandbox.New(sandbox.Options{Store: e.store, Config: e.cfg, Factories: map[sandbox.ProviderID]sandbox.DriverFactory{
		sandbox.ProviderFake: func(row db.CloudServiceRow) (sandbox.Driver, error) {
			if d, ok := e.drivers[row.ID]; ok {
				return d, nil
			}
			return nil, errors.New("not a test service")
		}},
		Billing: e.bill, Tokens: tokens{}, Nodes: &nodes{up: map[string]bool{"*": true}}, Scope: e.svc.Scope()})
	if err := svc2.LoadServices(context.Background()); err != nil {
		t.Fatal(err)
	}
	svc2.Reconcile(context.Background())
	if r := e.get(st.Row.ID); r.State != protocol.CloudSandboxPaused {
		t.Fatalf("after restart: %s (events %v)", r.State, eventTypes(e.events(st.Row.ID)))
	}
}
