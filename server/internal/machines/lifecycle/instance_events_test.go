package lifecycle

import (
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/machines"
)

// downInstance marks the machine's current instance stopped in the fake provider and drops its
// daemon, as an agent37 instance that failed or was stopped would look.
func (h *harness) downInstance(m machines.Machine) {
	h.t.Helper()
	h.prov.mu.Lock()
	in := h.prov.insts[h.prov.ref(m.ID, m.Generation)]
	if in == nil {
		h.prov.mu.Unlock()
		h.t.Fatalf("no instance for %s g%d", m.ID, m.Generation)
	}
	in.state = machines.InstanceStopped
	h.prov.mu.Unlock()
	h.nodes.set(machines.NodeIDFor(m.ID), false)
}

func TestOnInstanceDownRecoversReadyMachine(t *testing.T) {
	h := newHarness(t, machines.ProviderDocker, dockerCaps, nil)
	m := h.createReady()
	_, startsBefore, _, _, _, _ := h.prov.snapshot()

	h.downInstance(m)
	h.c.OnInstanceDown(m.ID, m.Generation, "agent37 instance x failed: provisioning_failed")
	h.waitFor("recovery", func() bool {
		_, starts, _, _, _, _ := h.prov.snapshot()
		return starts > startsBefore && h.c.connected(m) && !h.c.busy(m.ID)
	})
	if got := h.machine(m.ID); got.State != machines.StateReady {
		t.Fatalf("recovered: %s", got.State)
	}
	ev := h.sink.find(evReconcilerRecover)
	if len(ev) != 1 || ev[0].Data["source"] != "provider_event" || ev[0].Data["reason"] != "agent37 instance x failed: provisioning_failed" {
		t.Fatalf("recover event: %+v", ev)
	}
}

func TestOnInstanceDownIgnoresStaleOrIrrelevantEvents(t *testing.T) {
	h := newHarness(t, machines.ProviderDocker, dockerCaps, nil)
	m := h.createReady()
	_, startsBefore, stopsBefore, _, _, _ := h.prov.snapshot()
	settle := func() {
		time.Sleep(30 * time.Millisecond)
		h.waitFor("no flight", func() bool { return !h.c.busy(m.ID) })
	}
	unchanged := func(what string) {
		t.Helper()
		_, starts, stops, _, _, _ := h.prov.snapshot()
		if starts != startsBefore || stops != stopsBefore || len(h.sink.find(evReconcilerRecover)) != 0 {
			t.Fatalf("%s: acted on the event (starts %d→%d, stops %d→%d)", what, startsBefore, starts, stopsBefore, stops)
		}
		if got := h.machine(m.ID); got.State != machines.StateReady || !h.c.connected(m) {
			t.Fatalf("%s: machine %s connected=%v", what, got.State, h.c.connected(m))
		}
	}

	// The provider still reports the instance running (an out-of-order event): ignored.
	h.c.OnInstanceDown(m.ID, m.Generation, "late failed event")
	settle()
	unchanged("instance still running")

	// An event about another generation than the current one: ignored (0 means unknown).
	h.downInstance(m)
	h.nodes.set(machines.NodeIDFor(m.ID), true)
	h.c.OnInstanceDown(m.ID, m.Generation+1, "other generation")
	settle()
	unchanged("other generation")

	// Unknown machine and empty id: ignored.
	h.c.OnInstanceDown("no-such-machine", 0, "x")
	h.c.OnInstanceDown("", 0, "x")
	settle()
	unchanged("unknown machine")

	// A sleeping machine (ton618 stopped it itself): ignored.
	h.prov.mu.Lock()
	h.prov.insts[h.prov.ref(m.ID, m.Generation)].state = machines.InstanceRunning
	h.prov.mu.Unlock()
	slept := h.sleepNow(m.ID)
	_, startsBefore, stopsBefore, _, _, _ = h.prov.snapshot()
	h.c.OnInstanceDown(m.ID, slept.Generation, "agent37 instance x sleeping")
	time.Sleep(30 * time.Millisecond)
	_, starts, _, _, _, _ := h.prov.snapshot()
	if got := h.machine(m.ID); got.State != machines.StateSleeping || starts != startsBefore {
		t.Fatalf("sleeping machine woken by a provider event: %s starts %d→%d", got.State, startsBefore, starts)
	}
}
