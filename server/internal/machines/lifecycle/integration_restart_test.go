package lifecycle

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/machines"
)

// restartingProvider is the fake provider plus machines.Restarter (agent37-like: its Stop keeps
// processes, so a lost daemon must be restarted in place).
type restartingProvider struct {
	*fakeProvider
	rmu      sync.Mutex
	restarts int
}

func (p *restartingProvider) Restart(_ context.Context, inst machines.Instance) (machines.InstanceStatus, error) {
	p.rmu.Lock()
	p.restarts++
	p.rmu.Unlock()
	p.mu.Lock()
	if in, ok := p.insts[inst.ProviderRef]; ok {
		in.state, in.detail = machines.InstanceRunning, ""
	}
	st := p.status(inst.ProviderRef)
	p.mu.Unlock()
	p.up(inst.MachineID)
	return st, nil
}

func (p *restartingProvider) restartCount() int {
	p.rmu.Lock()
	defer p.rmu.Unlock()
	return p.restarts
}

func TestLostDaemonOnRunningInstanceRestartsInPlace(t *testing.T) {
	h := newHarness(t, machines.ProviderDocker, dockerCaps, nil)
	rp := &restartingProvider{fakeProvider: h.prov}
	h.c.reg.Register(rp) // same provider id: replaces the plain fake
	h.c.reconnectGrace = 50 * time.Millisecond
	m := h.createReady()
	h.startWatching()

	h.nodes.drop(machines.NodeIDFor(m.ID)) // the container keeps running, its daemon is gone
	got := h.waitRecovered(m.ID)
	if got.Generation != 1 {
		t.Fatalf("an in-place restart keeps the generation, got %d", got.Generation)
	}
	if rp.restartCount() != 1 {
		t.Fatalf("restarts: %d", rp.restartCount())
	}
	if _, starts, stops, _, _, _ := h.prov.snapshot(); starts != 0 || stops != 0 {
		t.Fatalf("Restarter providers are not stopped and started: starts %d stops %d", starts, stops)
	}
}

func TestProviderDownEventsGoThroughCrashLoopBreaker(t *testing.T) {
	h := newHarness(t, machines.ProviderDocker, dockerCaps, nil)
	h.c.recoverBackoff = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}
	m := h.createReady()
	ctx := context.Background()
	lease, err := h.c.EnsureReady(ctx, m.TargetID, "th", "turn-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	lease.Release(ctx)

	for i := 1; i <= 3; i++ {
		h.downInstance(h.machine(m.ID))
		h.c.OnInstanceDown(m.ID, 0, "agent37 instance failed")
		h.waitFor("recover event", func() bool { return len(recoverEvents(h)) == i })
		h.waitRecovered(m.ID)
	}
	if ev := recoverEvents(h); ev[0].Data["source"] != "provider_event" {
		t.Fatalf("source: %+v", ev[0].Data)
	}
	h.downInstance(h.machine(m.ID))
	h.c.OnInstanceDown(m.ID, 0, "agent37 instance failed")
	got := h.waitState(m.ID, machines.StateError)
	if got.StateReason != crashLoopReason {
		t.Fatalf("a sandbox failing through provider events must trip the breaker, got %q", got.StateReason)
	}
}
