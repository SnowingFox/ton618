package lifecycle

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

func TestRunLeaseHeartbeatAndExpiry(t *testing.T) {
	h := newHarness(t, machines.ProviderDocker, dockerCaps, func(p *machines.Policy) { p.RunLeaseMax = 3 * time.Second })
	m := h.createReady()
	ctx := context.Background()

	tl, err := h.c.AcquireRunLease(ctx, m.ID, "turn-1")
	if err != nil {
		t.Fatal(err)
	}
	l := tl.(*runLease)
	first := l.LeaseID()
	row := func() machines.Lease {
		h.store.mu.Lock()
		defer h.store.mu.Unlock()
		return h.store.leases[l.LeaseID()]
	}
	initial := row().ExpiresAt
	h.clock.Advance(500 * time.Millisecond)
	h.waitFor("heartbeat renewal", func() bool { return row().ExpiresAt.After(initial) })

	// A stalled holder whose lease ran out takes a fresh one on the next heartbeat.
	h.clock.Advance(2 * time.Second)
	h.waitFor("lease re-acquired", func() bool { return l.LeaseID() != first })
	if r := row(); r.Kind != machines.LeaseAgentRun || r.Holder != "turn-1" || r.MaxUntil == nil {
		t.Fatalf("re-acquired lease: %+v", r)
	}

	// The heartbeat stops at RunLeaseMax.
	h.clock.Advance(2 * time.Second)
	h.waitFor("heartbeat to stop at max", func() bool {
		select {
		case <-l.done:
			return true
		default:
			return false
		}
	})
	l.Release(ctx)

	// A crashed holder's lease is expired by the reconciler, which moves last_active_at.
	now := h.clock.Now()
	if _, err := h.store.AcquireLease(ctx, machines.Lease{ID: "crashed", MachineID: m.ID, Kind: machines.LeaseAgentRun, ExpiresAt: now.Add(time.Second)}); err != nil {
		t.Fatal(err)
	}
	h.clock.Advance(2 * time.Second)
	h.c.reconcile(ctx)
	if ev := h.sink.find(evLeaseExpired); len(ev) == 0 || ev[len(ev)-1].Data["leaseId"] != "crashed" {
		t.Fatalf("lease.expired: %+v", ev)
	}
	if got := h.machine(m.ID); got.LastActiveAt.Before(now.Add(time.Second)) {
		t.Fatalf("last_active_at not moved to the expiry: %s", got.LastActiveAt)
	}
	if len(h.sink.find(evLeaseAcquired)) == 0 || len(h.sink.find(evLeaseReleased)) == 0 {
		t.Fatal("lease.acquired / lease.released not emitted")
	}
}

func TestIdleSleepAndKeepAwake(t *testing.T) {
	h := newHarness(t, machines.ProviderDocker, dockerCaps, nil)
	m := h.createReady()
	ctx := context.Background()

	// Not idle long enough.
	h.clock.Advance(time.Minute)
	h.c.reconcile(ctx)
	if got := h.machine(m.ID); got.State != machines.StateReady {
		t.Fatalf("slept early: %s", got.State)
	}
	d, _ := h.c.Detail(ctx, m.ID, false)
	if d.DisplayStatus != DisplayIdle || d.SleepsInSeconds == nil || *d.SleepsInSeconds != 60 {
		t.Fatalf("idle detail: %s %v", d.DisplayStatus, d.SleepsInSeconds)
	}

	// Keep awake for 1h: the reconciler leaves it alone past the idle timer.
	if _, err := h.c.KeepAwake(ctx, m.ID, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := h.c.KeepAwake(ctx, m.ID, 9); err == nil {
		t.Fatal("keep-awake hours must be 1..4")
	}
	d, _ = h.c.Detail(ctx, m.ID, false)
	if d.DisplayStatus != DisplayActive || d.SleepsInSeconds != nil || d.KeepAwakeUntil == nil || len(d.ActiveLeases) != 1 {
		t.Fatalf("kept-awake detail: %+v", d)
	}
	h.clock.Advance(30 * time.Minute)
	h.c.reconcile(ctx)
	if got := h.machine(m.ID); got.State != machines.StateReady {
		t.Fatalf("keep-awake must block sleep, got %s", got.State)
	}

	// Once keep-awake ends the idle countdown starts from its expiry.
	h.clock.Advance(31 * time.Minute)
	h.c.reconcile(ctx)
	if got := h.machine(m.ID); got.State != machines.StateReady || got.KeepAwakeUntil != nil {
		t.Fatalf("after keep-awake: %s keepAwakeUntil=%v", got.State, got.KeepAwakeUntil)
	}
	h.clock.Advance(3 * time.Minute)
	h.c.reconcile(ctx)
	got := h.waitState(m.ID, machines.StateSleeping)
	if got.SleptAt == nil || got.AwakeSince != nil || got.StateReason != "idle" || got.LastCheckpointID == "" {
		t.Fatalf("slept machine: %+v", got)
	}
	_, _, stops, _, _, _ := h.prov.snapshot()
	if stops != 1 {
		t.Fatalf("stops: %d", stops)
	}
	if captures, _ := h.cps.counts(); captures != 1 {
		t.Fatalf("checkpoint before sleep: %d", captures)
	}
	if contains(h.nodes.disconnects, machines.NodeIDFor(m.ID)) == false {
		t.Fatal("node not disconnected on sleep")
	}
	if len(h.sink.find(telemetry.EventMachineSleep)) != 1 {
		t.Fatal("machine.sleeping not emitted")
	}
	d, _ = h.c.Detail(ctx, m.ID, false)
	if d.HibernatesAt == nil || d.ReclaimsAt == nil || !d.ReclaimsAt.Equal(got.SleptAt.Add(14*24*time.Hour)) {
		t.Fatalf("sleeping detail timers: %v %v", d.HibernatesAt, d.ReclaimsAt)
	}
}

func TestManualSleepRefusedWhileTurnRuns(t *testing.T) {
	h := newHarness(t, machines.ProviderDocker, dockerCaps, nil)
	m := h.createReady()
	ctx := context.Background()
	lease, err := h.c.EnsureReady(ctx, m.TargetID, "th", "turn", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.c.Sleep(ctx, m.ID, ""); err != ErrMachineBusy {
		t.Fatalf("sleep during a turn: %v", err)
	}
	h.clock.Advance(10 * time.Minute)
	lease.(*runLease).renew(h.clock.Now())
	h.c.reconcile(ctx)
	if got := h.machine(m.ID); got.State != machines.StateReady {
		t.Fatalf("a held machine must not idle-sleep: %s", got.State)
	}
	lease.Release(ctx)
	h.sleepNow(m.ID)
}

func TestHibernateReclaimAndWakeFromCheckpoint(t *testing.T) {
	h := newHarness(t, machines.ProviderDocker, dockerCaps, nil)
	m := h.createReady()
	ctx := context.Background()
	h.sleepNow(m.ID)

	h.clock.Advance(25 * time.Hour)
	h.c.reconcile(ctx)
	hib := h.waitState(m.ID, machines.StateHibernated)
	if hib.HibernatedAt == nil {
		t.Fatal("hibernated_at not set")
	}
	_, _, _, destroys, _, _ := h.prov.snapshot()
	if len(destroys) != 1 || !strings.HasSuffix(destroys[0], "keep=true") {
		t.Fatalf("hibernate must destroy the container and keep the volume: %v", destroys)
	}
	if _, revoked := h.tokens.snapshot(); !contains(revoked, machines.NodeIDFor(m.ID)) {
		t.Fatal("hibernate must revoke the node token")
	}

	h.clock.Advance(14 * 24 * time.Hour)
	h.c.reconcile(ctx)
	rec := h.waitState(m.ID, machines.StateReclaimed)
	if rec.ReclaimedAt == nil {
		t.Fatal("reclaimed_at not set")
	}
	_, _, _, _, volDeletes, _ := h.prov.snapshot()
	if len(volDeletes) != 1 || volDeletes[0] != "vol-"+m.ID+"@pool" {
		t.Fatalf("reclaim must delete the volume on its pool node: %v", volDeletes)
	}
	if len(h.sink.find(evMachineHibernated)) != 1 || len(h.sink.find(evMachineReclaimed)) != 1 {
		t.Fatal("hibernated/reclaimed events missing")
	}

	stages := &stageRecorder{}
	lease, err := h.c.EnsureReady(ctx, m.TargetID, "th", "turn", stages.fn)
	if err != nil {
		t.Fatalf("wake reclaimed: %v", err)
	}
	defer lease.Release(ctx)
	got := h.machine(m.ID)
	if got.State != machines.StateReady || got.Generation != 2 || got.ReclaimedAt != nil || lease.Generation() != 2 {
		t.Fatalf("woken machine: state %s gen %d reclaimedAt %v", got.State, got.Generation, got.ReclaimedAt)
	}
	creates, _, _, _, _, _ := h.prov.snapshot()
	req := creates[len(creates)-1]
	if req.Generation != 2 || req.VolumeRef != "" || req.NativeSnapshot != "" || req.Env["GALAXIA_MACHINE_GENERATION"] != "2" ||
		req.Env["GALAXIA_NODE_TOKEN"] != "ton_nt_"+m.ID[:4]+"_2" {
		t.Fatalf("reclaimed wake create: %+v", req)
	}
	issued, _ := h.tokens.snapshot()
	if last := issued[len(issued)-1]; last.gen != 2 || last.machineID != m.ID {
		t.Fatalf("token reissue: %+v", last)
	}
	if _, restores := h.cps.counts(); len(restores) != 1 || restores[0] != "cp-1@g2" {
		t.Fatalf("restore: %v", restores)
	}
	if !contains(stages.get(), "restoring") {
		t.Fatalf("stages: %v", stages.get())
	}
	if fresh := h.env.freshFlags(); fresh[len(fresh)-1] {
		t.Fatal("a restored instance is not a fresh boot")
	}
}

func TestCloudflareLikeWakeFromSnapshot(t *testing.T) {
	h := newHarness(t, machines.ProviderCloudflare, cloudflareCaps, nil)
	m := h.createReady()
	ctx := context.Background()
	h.sleepNow(m.ID)
	if _, revoked := h.tokens.snapshot(); !contains(revoked, machines.NodeIDFor(m.ID)) {
		t.Fatal("sleep on a provider without StopStart must revoke the token")
	}
	inst, _ := h.store.instance(m.ID, 1)
	if inst.State != machines.InstanceStopped || inst.VolumeRef != "snap-"+m.ID+"-g1" {
		t.Fatalf("stopped instance: %+v", inst)
	}

	lease, err := h.c.EnsureReady(ctx, m.TargetID, "th", "turn", nil)
	if err != nil {
		t.Fatal(err)
	}
	got := h.machine(m.ID)
	if got.Generation != 2 || got.State != machines.StateReady {
		t.Fatalf("cf wake: gen %d state %s", got.Generation, got.State)
	}
	creates, starts, _, _, _, keepAlives := h.prov.snapshot()
	req := creates[len(creates)-1]
	if starts != 0 || req.NativeSnapshot != "snap-"+m.ID+"-g1" || req.Generation != 2 {
		t.Fatalf("cf wake must create a new generation from the snapshot: starts %d req %+v", starts, req)
	}
	for _, k := range []string{"GALAXIA_NODE_ID", "GALAXIA_MACHINE_ID", "GALAXIA_MACHINE_GENERATION", "GALAXIA_WORKSPACE_ID", "GALAXIA_NODE_TOKEN"} {
		if req.Env[k] == "" {
			t.Fatalf("cf env %s missing: %+v", k, req.Env)
		}
	}
	if _, restores := h.cps.counts(); len(restores) != 0 {
		t.Fatalf("a snapshot wake must not restore the portable checkpoint: %v", restores)
	}
	if keepAlives == 0 {
		t.Fatal("ManagedLifecycle provider got no KeepAlive")
	}
	// KeepAlive is throttled per machine.
	tl, _ := h.c.AcquireRunLease(ctx, m.ID, "other")
	_, _, _, _, _, after := h.prov.snapshot()
	if after != keepAlives {
		t.Fatalf("KeepAlive not throttled: %d → %d", keepAlives, after)
	}
	tl.Release(ctx)
	lease.Release(ctx)

	// Hibernate is state only; reclaim destroys and deletes the snapshot.
	h.sleepNow(m.ID)
	_, _, _, destroysBefore, _, _ := h.prov.snapshot()
	h.clock.Advance(25 * time.Hour)
	h.c.reconcile(ctx)
	h.waitState(m.ID, machines.StateHibernated)
	_, _, _, destroys, _, _ := h.prov.snapshot()
	if len(destroys) != len(destroysBefore) {
		t.Fatalf("cf hibernate must not destroy: %v", destroys)
	}
	h.clock.Advance(14 * 24 * time.Hour)
	h.c.reconcile(ctx)
	h.waitState(m.ID, machines.StateReclaimed)
	_, _, _, destroys, volDeletes, _ := h.prov.snapshot()
	if len(destroys) != len(destroysBefore)+1 || len(volDeletes) != 1 || !strings.HasPrefix(volDeletes[0], "snap-"+m.ID+"-g2") {
		t.Fatalf("cf reclaim: destroys %v volumes %v", destroys, volDeletes)
	}
}

func TestReconcilerDestroysOrphans(t *testing.T) {
	h := newHarness(t, machines.ProviderDocker, dockerCaps, nil)
	m := h.createReady()
	ctx := context.Background()
	gone := machines.Machine{ID: "gone1", WorkspaceID: "default", Provider: machines.ProviderDocker, State: machines.StateDeleted, Generation: 1}
	h.store.put(gone)

	// Generation 2 is current; generation 1's container is still listed.
	if _, err := h.store.TransitionMachine(ctx, m.ID, h.machine(m.ID).StateVersion, func(x *machines.Machine) { x.Generation = 2 }); err != nil {
		t.Fatal(err)
	}
	if _, err := h.store.CreateInstance(ctx, machines.Instance{MachineID: m.ID, Generation: 2, ProviderRef: fmt.Sprintf("pool/m-%s-g2", m.ID), State: machines.InstanceRunning}); err != nil {
		t.Fatal(err)
	}
	h.prov.mu.Lock()
	h.prov.listExtra = []machines.InstanceStatus{
		{ProviderRef: "pool/m-ghost-g1", State: machines.InstanceRunning},
		{ProviderRef: "pool/m-gone1-g1", State: machines.InstanceStopped},
		{ProviderRef: "pool/m-prebuild-abc123-g1", State: machines.InstanceRunning},
		{ProviderRef: fmt.Sprintf("pool/m-%s-g2", m.ID), State: machines.InstanceRunning},
	}
	h.prov.mu.Unlock()
	h.nodes.set(machines.NodeIDFor(m.ID), true)

	h.c.reconcile(ctx)
	_, _, _, destroys, _, _ := h.prov.snapshot()
	want := map[string]bool{
		"pool/m-ghost-g1 keep=false": true, "pool/m-gone1-g1 keep=false": true,
		fmt.Sprintf("pool/m-%s-g1 keep=true", m.ID): true,
	}
	if len(destroys) != len(want) {
		t.Fatalf("destroys: %v", destroys)
	}
	for _, d := range destroys {
		if !want[d] {
			t.Fatalf("unexpected destroy %q (all: %v)", d, destroys)
		}
	}
	if ev := h.sink.find(evReconcilerOrphan); len(ev) != 3 {
		t.Fatalf("orphan events: %d", len(ev))
	}
}

func TestReconcilerRetriesStuckStateThenErrors(t *testing.T) {
	h := newHarness(t, machines.ProviderDocker, dockerCaps, nil)
	ctx := context.Background()

	// A machine stuck waking is retried and recovers.
	m := h.createReady()
	if _, err := h.c.transition(ctx, h.machine(m.ID), func(x *machines.Machine) { x.State = machines.StateWaking }); err != nil {
		t.Fatal(err)
	}
	h.nodes.set(machines.NodeIDFor(m.ID), false)
	h.clock.Advance(3 * time.Second)
	h.c.reconcile(ctx)
	h.waitState(m.ID, machines.StateReady)
	if len(h.sink.find(evReconcilerRetry)) != 1 {
		t.Fatal("reconciler.retry not emitted")
	}

	// One that stays stuck (another server holds its lock) moves to error on the next pass.
	m2 := h.createReady()
	if _, err := h.c.transition(ctx, h.machine(m2.ID), func(x *machines.Machine) { x.State = machines.StateBooting }); err != nil {
		t.Fatal(err)
	}
	tok, err := h.c.kv.TryLock(ctx, "machine:"+m2.ID, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	h.clock.Advance(3 * time.Second)
	h.c.reconcile(ctx)
	h.waitFor("retry flight to give up", func() bool { return !h.c.busy(m2.ID) })
	if got := h.machine(m2.ID); got.State != machines.StateBooting {
		t.Fatalf("locked retry must not change state: %s", got.State)
	}
	_ = h.c.kv.Unlock(ctx, "machine:"+m2.ID, tok)
	h.c.reconcile(ctx)
	got := h.waitState(m2.ID, machines.StateError)
	if !strings.Contains(got.Error, "stuck booting") || got.AwakeSince != nil {
		t.Fatalf("stuck machine: %+v", got)
	}
	if len(h.sink.find(evReconcilerStuck)) != 1 || len(h.sink.find(telemetry.EventMachineError)) != 1 {
		t.Fatal("stuck/error events missing")
	}
}

func TestReconcilerRecoversLostDaemon(t *testing.T) {
	h := newHarness(t, machines.ProviderDocker, dockerCaps, nil)
	m := h.createReady()
	ctx := context.Background()
	h.nodes.set(machines.NodeIDFor(m.ID), false)
	h.c.reconcile(ctx) // first sighting: grace period
	if len(h.sink.find(telemetry.EventNodeDisconnected)) != 0 {
		t.Fatal("disconnect reported before the grace period")
	}
	h.clock.Advance(61 * time.Second)
	h.c.reconcile(ctx)
	if len(h.sink.find(telemetry.EventNodeDisconnected)) != 1 {
		t.Fatal("node.disconnected not emitted")
	}
	h.waitFor("daemon back", func() bool { return h.c.connected(m) && !h.c.busy(m.ID) })
	if got := h.machine(m.ID); got.State != machines.StateReady || got.Generation != 1 {
		t.Fatalf("recovered: %s gen %d", got.State, got.Generation)
	}
}

func TestMeteringWindowsAndWindDown(t *testing.T) {
	h := newHarness(t, machines.ProviderDocker, dockerCaps, nil)
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	h.clock.Freeze(t0)
	m := h.createReady()
	ctx := context.Background()
	if m.AwakeSince == nil || !m.AwakeSince.Equal(t0) {
		t.Fatalf("awake_since: %v", m.AwakeSince)
	}

	h.clock.Advance(150 * time.Second)
	h.c.meterTick(ctx)
	h.c.meterTick(ctx) // idempotent: no new windows
	h.clock.Advance(20 * time.Second)
	h.sleepNow(m.ID)

	u := h.bill.usage()
	wantKeys := []string{
		fmt.Sprintf("machine:%s:%d", m.ID, t0.Unix()),
		fmt.Sprintf("machine:%s:%d", m.ID, t0.Add(60*time.Second).Unix()),
		fmt.Sprintf("machine:%s:%d", m.ID, t0.Add(120*time.Second).Unix()),
		fmt.Sprintf("machine:%s:winddown:%d", m.ID, t0.Add(170*time.Second).Unix()),
	}
	if len(u) != len(wantKeys) {
		t.Fatalf("usage records: %+v", u)
	}
	for i, k := range wantKeys {
		if u[i].IdempotencyKey != k || u[i].Size != "small" || u[i].WorkspaceID != "default" || u[i].MachineID != m.ID {
			t.Fatalf("usage %d: %+v (want key %s)", i, u[i], k)
		}
	}
	if u[0].AwakeSeconds != 60 || u[2].AwakeSeconds != 50 || !u[2].To.Equal(t0.Add(170*time.Second)) {
		t.Fatalf("window seconds: %d %d", u[0].AwakeSeconds, u[2].AwakeSeconds)
	}
	if !u[3].WindDown || u[3].AwakeSeconds != 120 || u[2].WindDown {
		t.Fatalf("wind-down: %+v", u[3])
	}
	// Asleep: nothing more is metered.
	h.clock.Advance(5 * time.Minute)
	h.c.meterTick(ctx)
	if len(h.bill.usage()) != len(wantKeys) {
		t.Fatal("a sleeping machine was metered")
	}
}

func TestSizeChangeAppliesOnNextBootAndDelete(t *testing.T) {
	h := newHarness(t, machines.ProviderDocker, dockerCaps, nil)
	m := h.createReady()
	ctx := context.Background()
	medium := "medium"
	if _, err := h.c.Update(ctx, m.ID, nil, &medium); err != nil {
		t.Fatal(err)
	}
	h.sleepNow(m.ID)
	if _, err := h.c.Wake(ctx, m.ID); err != nil {
		t.Fatal(err)
	}
	got := h.waitState(m.ID, machines.StateReady)
	creates, _, _, _, _, _ := h.prov.snapshot()
	req := creates[len(creates)-1]
	if got.Generation != 2 || req.Size.ID != "medium" || req.VolumeRef != "vol-"+m.ID || got.Metadata[metaRunningSize] != "medium" {
		t.Fatalf("resize wake: gen %d req %+v", got.Generation, req)
	}

	if err := h.c.Delete(ctx, m.ID); err != nil {
		t.Fatal(err)
	}
	if got := h.machine(m.ID); got.State != machines.StateDeleted {
		t.Fatalf("deleted state: %s", got.State)
	}
	_, _, _, destroys, volDeletes, _ := h.prov.snapshot()
	if !contains(destroys, fmt.Sprintf("pool/m-%s-g2 keep=false", m.ID)) || len(volDeletes) == 0 {
		t.Fatalf("delete must destroy the instance and its volume: %v %v", destroys, volDeletes)
	}
	if len(h.store.removedTargets) != 1 || !contains(h.broadcastTypes(m.ID), "machine.deleted") {
		t.Fatal("target removal / machine.deleted broadcast missing")
	}
	if list, _ := h.c.List(ctx, "", ""); len(list) != 0 {
		t.Fatalf("deleted machine listed: %d", len(list))
	}
	if _, err := h.c.EnsureReady(ctx, m.TargetID, "th", "tu", nil); err != machines.ErrDeleted {
		t.Fatalf("EnsureReady on a deleted machine: %v", err)
	}
}
