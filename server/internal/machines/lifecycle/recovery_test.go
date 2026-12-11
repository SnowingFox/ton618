package lifecycle

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// startWatching runs the controller's loops (and its disconnect subscription) for a test.
func (h *harness) startWatching() {
	h.t.Helper()
	h.c.Start(context.Background())
	h.nodes.mu.Lock()
	n := len(h.nodes.listeners)
	h.nodes.mu.Unlock()
	if n != 1 {
		h.t.Fatalf("Start must subscribe to node disconnects once, got %d listeners", n)
	}
}

// waitRecovered waits until the machine is ready with its daemon connected and nothing in flight.
func (h *harness) waitRecovered(id string) machines.Machine {
	h.t.Helper()
	h.waitFor("machine "+id+" recovered", func() bool {
		m, _ := h.store.GetMachine(context.Background(), id)
		return m.State == machines.StateReady && h.c.connected(m) && !h.c.busy(id)
	})
	return h.machine(id)
}

func recoverEvents(h *harness) []telemetry.Event { return h.sink.find(evMachineRecover) }

func TestDisconnectWithDeadInstanceRecoversAtOnce(t *testing.T) {
	h := newHarness(t, machines.ProviderDocker, dockerCaps, nil)
	h.c.reconnectGrace = time.Hour // a dead instance must not wait for the daemon at all
	h.c.recoverBackoff = []time.Duration{10 * time.Millisecond}
	m := h.createReady()
	h.startWatching()

	// The container was OOM-killed under a turn: its daemon drops with it. The fake clock never
	// moves, so the reconciler's 60s grace cannot be what recovers it.
	h.prov.crash(m.ID, 1, machines.InstanceStopped, "exited (exit 137, out of memory)")
	got := h.waitRecovered(m.ID)
	if got.Generation != 1 {
		t.Fatalf("a stopped docker instance restarts in place, got generation %d", got.Generation)
	}
	if _, starts, _, _, _, _ := h.prov.snapshot(); starts != 1 {
		t.Fatalf("starts: %d", starts)
	}
	ev := recoverEvents(h)
	if len(ev) != 1 || ev[0].Data["attempt"] != 1 || ev[0].Data["cause"] != causeOOM || ev[0].Data["source"] != "disconnect" {
		t.Fatalf("machine.recover: %+v", ev)
	}
	if len(h.sink.find(telemetry.EventMachineOOM)) != 1 || len(h.sink.find(telemetry.EventNodeDisconnected)) != 1 {
		t.Fatal("machine.oom / node.disconnected not emitted")
	}

	// A missing container (removed under us) is recovered at once too, as a new generation.
	h.prov.crash(m.ID, 1, machines.InstanceMissing, "")
	h.waitFor("recreated", func() bool {
		cur, _ := h.store.GetMachine(context.Background(), m.ID)
		return cur.Generation == 2 && cur.State == machines.StateReady && h.c.connected(cur) && !h.c.busy(m.ID)
	})
	if ev := recoverEvents(h); len(ev) != 2 || ev[1].Data["attempt"] != 2 || ev[1].Data["cause"] != causeMissing {
		t.Fatalf("second machine.recover: %+v", ev)
	}
}

func TestDisconnectWithRunningInstanceWaitsForGrace(t *testing.T) {
	h := newHarness(t, machines.ProviderDocker, dockerCaps, nil)
	h.c.reconnectGrace = 300 * time.Millisecond // stands in for Policy.DisconnectGrace (15s)
	m := h.createReady()
	h.startWatching()
	nodeID := machines.NodeIDFor(m.ID)

	// The daemon comes back within the grace: nothing is recovered.
	h.nodes.drop(nodeID)
	time.Sleep(50 * time.Millisecond)
	h.nodes.set(nodeID, true)
	time.Sleep(400 * time.Millisecond)
	if ev := recoverEvents(h); len(ev) != 0 || h.c.busy(m.ID) {
		t.Fatalf("a daemon that reconnected within the grace was recovered: %+v", ev)
	}

	// It stays away: after the grace the running container is restarted.
	start := time.Now()
	h.nodes.drop(nodeID)
	time.Sleep(150 * time.Millisecond)
	if ev := recoverEvents(h); len(ev) != 0 {
		t.Fatalf("recovered before the grace ran out: %+v", ev)
	}
	got := h.waitRecovered(m.ID)
	if waited := time.Since(start); waited < 300*time.Millisecond {
		t.Fatalf("recovered after %s, before the grace", waited)
	}
	ev := recoverEvents(h)
	if len(ev) != 1 || ev[0].Data["cause"] != causeDaemonLost || got.Generation != 1 {
		t.Fatalf("machine.recover: %+v gen %d", ev, got.Generation)
	}
	if _, starts, stops, _, _, _ := h.prov.snapshot(); starts != 1 || stops != 1 {
		t.Fatalf("a running container whose daemon is gone is restarted (stop+start), got starts %d stops %d", starts, stops)
	}
}

func TestCrashLoopBreakerStopsRecoveringUntilUserIntent(t *testing.T) {
	h := newHarness(t, machines.ProviderDocker, dockerCaps, nil)
	h.c.recoverBackoff = []time.Duration{10 * time.Millisecond, 20 * time.Millisecond, 30 * time.Millisecond}
	m := h.createReady()
	ctx := context.Background()
	h.startWatching()

	// The turn that will see the crashes (its EnsureReady resets the counter once).
	lease, err := h.c.EnsureReady(ctx, m.TargetID, "th", "turn-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	lease.Release(ctx)

	for i := 1; i <= 3; i++ {
		h.prov.crash(m.ID, 1, machines.InstanceStopped, "exited (exit 1)")
		h.waitFor("recover event", func() bool { return len(recoverEvents(h)) == i })
		h.waitRecovered(m.ID)
	}
	ev := recoverEvents(h)
	for i, e := range ev {
		if e.Data["attempt"] != i+1 || e.Data["cause"] != causeExited {
			t.Fatalf("recover %d: %+v", i+1, e.Data)
		}
	}
	if _, ok := ev[0].Data["delayMs"]; ok || ev[1].Data["delayMs"] != int64(10) || ev[2].Data["delayMs"] != int64(20) {
		t.Fatalf("back-off between recoveries: %v %v %v", ev[0].Data["delayMs"], ev[1].Data["delayMs"], ev[2].Data["delayMs"])
	}

	// The 4th crash inside the window trips the breaker: error, crash_loop, not recovered.
	_, startsBefore, _, _, _, _ := h.prov.snapshot()
	h.prov.crash(m.ID, 1, machines.InstanceStopped, "exited (exit 1)")
	got := h.waitState(m.ID, machines.StateError)
	if got.StateReason != crashLoopReason || got.Error != "The sandbox crashed 4 times in 10m 0s; send a message to try again" || got.AwakeSince != nil {
		t.Fatalf("crash-looping machine: reason %q error %q awakeSince %v", got.StateReason, got.Error, got.AwakeSince)
	}
	if ev := recoverEvents(h); len(ev) != 4 || ev[3].Data["crashLoop"] != true || ev[3].Severity != "error" {
		t.Fatalf("trip event: %+v", ev)
	}
	if errs := h.sink.find(telemetry.EventMachineError); len(errs) != 1 || errs[0].Data["code"] != crashLoopReason {
		t.Fatalf("machine.error: %+v", errs)
	}

	// The reconciler leaves it alone, however long it waits.
	h.clock.Advance(2 * time.Minute)
	h.c.reconcile(ctx)
	h.clock.Advance(nodeGrace + time.Second)
	h.c.reconcile(ctx)
	if cur := h.machine(m.ID); cur.State != machines.StateError || h.c.busy(m.ID) {
		t.Fatalf("reconciler touched a crash-looping machine: %s", cur.State)
	}
	if _, starts, _, _, _, _ := h.prov.snapshot(); starts != startsBefore {
		t.Fatalf("crash-looping machine restarted: %d → %d", startsBefore, starts)
	}

	// The same turn asking again (its mid-turn recovery) is refused with ErrCrashLoop.
	stages := &stageRecorder{}
	if _, err := h.c.EnsureReady(ctx, m.TargetID, "th", "turn-1", stages.fn); !errors.Is(err, machines.ErrCrashLoop) ||
		!strings.Contains(err.Error(), "crashed 4 times") {
		t.Fatalf("same turn: %v", err)
	}
	if !contains(stages.get(), "failed") {
		t.Fatalf("stages: %v", stages.get())
	}

	// A new message is user intent: it resets the counter and wakes the machine.
	lease, err = h.c.EnsureReady(ctx, m.TargetID, "th", "turn-2", nil)
	if err != nil {
		t.Fatalf("new turn: %v", err)
	}
	defer lease.Release(ctx)
	if cur := h.machine(m.ID); cur.State != machines.StateReady || cur.StateReason == crashLoopReason {
		t.Fatalf("after a new turn: %s %q", cur.State, cur.StateReason)
	}
	h.c.mu.Lock()
	left := len(h.c.recoveries[m.ID])
	h.c.mu.Unlock()
	if left != 0 {
		t.Fatalf("crash counter not reset: %d", left)
	}
	h.prov.crash(m.ID, h.machine(m.ID).Generation, machines.InstanceStopped, "exited (exit 1)")
	h.waitFor("recover after reset", func() bool { return len(recoverEvents(h)) == 5 })
	if ev := recoverEvents(h); ev[4].Data["attempt"] != 1 {
		t.Fatalf("attempt after reset: %+v", ev[4].Data)
	}
	h.waitRecovered(m.ID)
}

func TestWakeAndKeepAwakeResetCrashCounter(t *testing.T) {
	h := newHarness(t, machines.ProviderDocker, dockerCaps, nil)
	m := h.createReady()
	ctx := context.Background()
	seed := func() {
		h.c.mu.Lock()
		h.c.recoveries[m.ID] = []time.Time{h.clock.Now(), h.clock.Now()}
		h.c.mu.Unlock()
	}
	count := func() int {
		h.c.mu.Lock()
		defer h.c.mu.Unlock()
		return len(h.c.recoveries[m.ID])
	}
	seed()
	if _, err := h.c.Wake(ctx, m.ID); err != nil || count() != 0 {
		t.Fatalf("wake: %v, counter %d", err, count())
	}
	seed()
	if _, err := h.c.KeepAwake(ctx, m.ID, 1); err != nil || count() != 0 {
		t.Fatalf("keep-awake: %v, counter %d", err, count())
	}
	// Recoveries older than the window do not count.
	h.c.mu.Lock()
	h.c.recoveries[m.ID] = []time.Time{h.clock.Now().Add(-11 * time.Minute), h.clock.Now().Add(-time.Minute)}
	n := len(h.c.recentRecoveriesLocked(m.ID, h.clock.Now()))
	h.c.mu.Unlock()
	if n != 1 {
		t.Fatalf("window: %d", n)
	}
}

func TestVolumeLossRecreatesFromSnapshotAndThreadCheckpoint(t *testing.T) {
	h := newHarness(t, machines.ProviderDocker, dockerCaps, nil)
	h.env.mu.Lock()
	h.env.plan.NativeSnapshot, h.env.plan.PrebuildID = "ton618-p-proj-64:abc", "pb-1"
	h.env.mu.Unlock()
	m := h.createReady()
	ctx := context.Background()
	// The sandbox belongs to a thread, whose latest checkpoint survives the disk.
	h.store.mu.Lock()
	row := h.store.machines[m.ID]
	row.ThreadID = "th-1"
	h.store.machines[m.ID] = row
	h.store.mu.Unlock()
	cp, err := h.cps.Capture(ctx, h.machine(m.ID), "turn")
	if err != nil || cp.ThreadID != "th-1" {
		t.Fatalf("capture: %+v %v", cp, err)
	}
	h.startWatching()

	// The container and its volume are gone (host disk lost, `docker volume rm`).
	h.prov.loseVolume("vol-" + m.ID)
	h.prov.crash(m.ID, 1, machines.InstanceMissing, "")
	h.waitFor("recreated", func() bool {
		cur, _ := h.store.GetMachine(ctx, m.ID)
		return cur.Generation == 2 && cur.State == machines.StateReady && h.c.connected(cur) && !h.c.busy(m.ID)
	})
	creates, _, _, _, _, _ := h.prov.snapshot()
	req := creates[len(creates)-1]
	if req.Generation != 2 || req.VolumeRef != "" || req.NativeSnapshot != "ton618-p-proj-64:abc" {
		t.Fatalf("a lost volume must not be reused; recreate from the project snapshot: %+v", req)
	}
	if _, restores := h.cps.counts(); len(restores) != 1 || restores[0] != cp.ID+"@g2" {
		t.Fatalf("the thread checkpoint must be restored: %v", restores)
	}
	if got := h.machine(m.ID); got.PrebuildID != "pb-1" {
		t.Fatalf("prebuild id: %q", got.PrebuildID)
	}
	if len(h.sink.find(evVolumeLost)) != 1 {
		t.Fatal("machine.volume_lost not emitted")
	}
	if fresh := h.env.freshFlags(); fresh[len(fresh)-1] {
		t.Fatal("a checkpoint restore is not a fresh boot")
	}
	if ev := recoverEvents(h); len(ev) != 1 || ev[0].Data["cause"] != causeMissing {
		t.Fatalf("machine.recover: %+v", ev)
	}
}

func TestEnsureReadyRecoversDisconnectedReadyMachine(t *testing.T) {
	h := newHarness(t, machines.ProviderDocker, dockerCaps, nil)
	m := h.createReady()
	ctx := context.Background()
	// No disconnect listener (Start not called): the turn itself notices the dead daemon.
	h.prov.crash(m.ID, 1, machines.InstanceStopped, "exited (exit 137, out of memory)")
	lease, err := h.c.EnsureReady(ctx, m.TargetID, "th", "turn-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Release(ctx)
	if !h.c.connected(h.machine(m.ID)) || lease.Generation() != 1 {
		t.Fatalf("not recovered: gen %d", lease.Generation())
	}
	if ev := recoverEvents(h); len(ev) != 1 || ev[0].Data["source"] != "turn" || ev[0].Data["cause"] != causeOOM {
		t.Fatalf("machine.recover: %+v", ev)
	}
}

func TestRecoverCauseAndBackoff(t *testing.T) {
	for _, tc := range []struct {
		st   machines.InstanceStatus
		want string
	}{
		{machines.InstanceStatus{State: machines.InstanceStopped, Detail: "exited (exit 137, out of memory)"}, causeOOM},
		{machines.InstanceStatus{State: machines.InstanceFailed, Detail: "oom_suspected"}, causeOOM},
		{machines.InstanceStatus{State: machines.InstanceStopped, Detail: "exited (exit 1)"}, causeExited},
		{machines.InstanceStatus{State: machines.InstanceFailed, Detail: "dead (exit 2)"}, causeExited},
		{machines.InstanceStatus{State: machines.InstanceMissing}, causeMissing},
		{machines.InstanceStatus{State: machines.InstanceDestroyed}, causeMissing},
		{machines.InstanceStatus{State: machines.InstanceRunning, Detail: "running"}, causeDaemonLost},
		{machines.InstanceStatus{}, causeDaemonLost},
	} {
		if got := recoverCause(tc.st); got != tc.want {
			t.Errorf("recoverCause(%+v) = %s, want %s", tc.st, got, tc.want)
		}
	}
	c := &Controller{recoverBackoff: defaultRecoverBackoff}
	want := []time.Duration{0, 5 * time.Second, 30 * time.Second, 2 * time.Minute, 2 * time.Minute}
	for i, w := range want {
		if got := c.recoverDelay(i + 1); got != w {
			t.Errorf("recoverDelay(%d) = %s, want %s", i+1, got, w)
		}
	}
	for d, want := range map[time.Duration]string{
		0: "0s", 45 * time.Second: "45s", 10 * time.Minute: "10m 0s", time.Hour + 5*time.Second: "1h 0m 5s",
		51*time.Hour + 4*time.Minute + 5*time.Second: "2d 3h 4m 5s",
	} {
		if got := formatDuration(d); got != want {
			t.Errorf("formatDuration(%s) = %q, want %q", d, got, want)
		}
	}
}
