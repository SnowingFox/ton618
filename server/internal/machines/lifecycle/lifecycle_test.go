package lifecycle

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

func TestCreateProvisionsToReady(t *testing.T) {
	h := newHarness(t, machines.ProviderDocker, dockerCaps, nil)
	m := h.createReady()

	if m.Generation != 1 || m.AwakeSince == nil || m.TargetID == "" || m.Metadata[metaRunningSize] != "small" {
		t.Fatalf("ready machine: %+v", m)
	}
	tgt := h.store.targets[m.TargetID]
	if tgt.NodeID != machines.NodeIDFor(m.ID) || tgt.Kind != "local" || tgt.DefaultCwd != "/workspace" {
		t.Fatalf("target: %+v", tgt)
	}
	if tgt.Env["TON618_API_URL"] != h.cfg.MachineBaseURL() || tgt.Env["TON618_MACHINE_ID"] != m.ID {
		t.Fatalf("target env: %+v", tgt.Env)
	}
	if tgt.Env["TON618_API_URL"] != "http://host.docker.internal:8628" {
		t.Fatalf("target must use the machine listener, got %q", tgt.Env["TON618_API_URL"])
	}

	creates, _, _, _, _, _ := h.prov.snapshot()
	if len(creates) != 1 {
		t.Fatalf("creates: %d", len(creates))
	}
	req := creates[0]
	if req.Generation != 1 || req.Image != "ton618/machine:test" || req.IdempotencyKey != m.ID+"/1" {
		t.Fatalf("create request: %+v", req)
	}
	env := req.Env
	want := map[string]string{
		"TON618_SERVER_WS": h.cfg.MachineWSURL(), "TON618_NODE_TOKEN": "ton_nt_" + m.ID[:4] + "_1",
		"CLAUDE_CONFIG_DIR": "/workspace/.ton618/claude", "TON618_NODE_ID": machines.NodeIDFor(m.ID),
		"TON618_MACHINE_ID": m.ID, "TON618_MACHINE_GENERATION": "1", "TON618_WORKSPACE_ID": "default",
		"NODE_ENV": "development",
	}
	for k, v := range want {
		if env[k] != v {
			t.Fatalf("env %s = %q, want %q", k, env[k], v)
		}
	}
	if env["TON618_SERVER_WS"] != "ws://host.docker.internal:8628/ws/nodes" {
		t.Fatalf("server ws: %q", env["TON618_SERVER_WS"])
	}
	inst, ok := h.store.instance(m.ID, 1)
	if !ok || inst.State != machines.InstanceRunning || inst.ProviderRef == "" || inst.VolumeRef != "vol-"+m.ID {
		t.Fatalf("instance: %+v", inst)
	}
	if fresh := h.env.freshFlags(); len(fresh) != 1 || !fresh[0] {
		t.Fatalf("boot fresh flags: %v", fresh)
	}
	if ev := h.sink.find(telemetry.EventMachineCreated); len(ev) != 1 || ev[0].Data["provider"] != "docker" {
		t.Fatalf("machine.created: %+v", ev)
	}
	if len(h.sink.find(evMachineReady)) != 1 {
		t.Fatal("machine.ready not emitted")
	}
	if types := h.broadcastTypes(m.ID); len(types) < 3 || types[0] != "machine.updated" {
		t.Fatalf("broadcasts: %v", types)
	}
}

func TestCreateValidates(t *testing.T) {
	h := newHarness(t, machines.ProviderCloudflare, cloudflareCaps, nil)
	ctx := context.Background()
	if _, err := h.c.Create(ctx, CreateInput{Size: "huge"}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("unknown size: %v", err)
	}
	if _, err := h.c.Create(ctx, CreateInput{Size: "ultra"}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("size the provider does not offer: %v", err)
	}
	if _, err := h.c.Create(ctx, CreateInput{Provider: "aws"}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("unconfigured provider: %v", err)
	}
	d, err := h.c.Create(ctx, CreateInput{Name: "later"})
	if err != nil || d.State != machines.StateSleeping || d.Provider != machines.ProviderCloudflare || d.DisplayStatus != DisplaySleeping {
		t.Fatalf("create without start: %+v %v", d, err)
	}
}

func TestOutOfCreditsRefusesWake(t *testing.T) {
	h := newHarness(t, machines.ProviderDocker, dockerCaps, nil)
	m := h.createReady()
	h.sleepNow(m.ID)
	h.bill.setAdmit(func(string) billing.Admission {
		return billing.Admission{Code: "out_of_credits", Message: "Out of credits: add balance"}
	})
	rec := &stageRecorder{}
	_, err := h.c.EnsureReady(context.Background(), m.TargetID, "th", "turn-1", rec.fn)
	if !errors.Is(err, machines.ErrOutOfCredits) || err.Error() != "Out of credits: add balance" {
		t.Fatalf("EnsureReady: %v", err)
	}
	if got := h.machine(m.ID); got.State != machines.StateSleeping {
		t.Fatalf("refused wake must leave the machine asleep, got %s", got.State)
	}
	if !contains(rec.get(), "admission") || !contains(rec.get(), "failed") {
		t.Fatalf("stages: %v", rec.get())
	}
	if len(h.sink.find("billing.admission_denied")) == 0 {
		t.Fatal("admission denial not recorded")
	}
	if leases, _ := h.store.ActiveLeases(context.Background(), m.ID, h.clock.Now()); len(leases) != 0 {
		t.Fatalf("refused turn must not keep a lease: %+v", leases)
	}

	h.bill.setAdmit(func(string) billing.Admission {
		return billing.Admission{Code: "plan_size_locked", Message: "The Ultra size needs the Pro plan"}
	})
	if _, err := h.c.Wake(context.Background(), m.ID); !errors.Is(err, machines.ErrCapacity) {
		t.Fatalf("plan-locked wake: %v", err)
	}
	if _, err := h.c.Create(context.Background(), CreateInput{Start: true}); !errors.Is(err, machines.ErrCapacity) {
		t.Fatalf("plan-locked create: %v", err)
	}
}

func TestEnsureReadyWakesSleepingMachine(t *testing.T) {
	h := newHarness(t, machines.ProviderDocker, dockerCaps, nil)
	m := h.createReady()
	h.sleepNow(m.ID)

	rec := &stageRecorder{}
	lease, err := h.c.EnsureReady(context.Background(), m.TargetID, "th", "turn-1", rec.fn)
	if err != nil {
		t.Fatalf("EnsureReady: %v", err)
	}
	stages := rec.get()
	for _, want := range []string{"admission", "scheduling", "waking", "booting", "setup", "ready"} {
		if !contains(stages, want) {
			t.Fatalf("stage %q missing from %v", want, stages)
		}
	}
	got := h.machine(m.ID)
	if got.State != machines.StateReady || got.Generation != 1 || lease.Generation() != 1 || lease.MachineID() != m.ID {
		t.Fatalf("after wake: state %s gen %d lease gen %d", got.State, got.Generation, lease.Generation())
	}
	creates, starts, _, _, _, _ := h.prov.snapshot()
	if len(creates) != 1 || starts != 1 {
		t.Fatalf("docker wake must restart the stopped container: creates %d starts %d", len(creates), starts)
	}
	leases, _ := h.store.ActiveLeases(context.Background(), m.ID, h.clock.Now())
	if len(leases) != 1 || leases[0].Kind != machines.LeaseAgentRun || leases[0].Holder != "turn-1" {
		t.Fatalf("leases: %+v", leases)
	}
	if fresh := h.env.freshFlags(); len(fresh) != 2 || fresh[1] {
		t.Fatalf("restart boots must not be fresh: %v", fresh)
	}
	if len(h.sink.find(telemetry.EventMachineWaking)) != 1 {
		t.Fatal("machine.waking not emitted")
	}

	before := h.machine(m.ID).LastActiveAt
	h.clock.Advance(time.Second)
	lease.Release(context.Background())
	lease.Release(context.Background()) // idempotent
	if l, _ := h.store.ActiveLeases(context.Background(), m.ID, h.clock.Now()); len(l) != 0 {
		t.Fatalf("lease not released: %+v", l)
	}
	if after := h.machine(m.ID).LastActiveAt; !after.After(before) {
		t.Fatal("Release must bump last_active_at")
	}
}

func TestEnsureReadyNotMachineAndIsAsleep(t *testing.T) {
	h := newHarness(t, machines.ProviderDocker, dockerCaps, nil)
	if _, err := h.c.EnsureReady(context.Background(), "ssh-target", "th", "tu", nil); !errors.Is(err, machines.ErrNotMachine) {
		t.Fatalf("persistent devbox: %v", err)
	}
	if h.c.IsAsleep(context.Background(), "ssh-target") {
		t.Fatal("a devbox is never asleep")
	}
	m := h.createReady()
	if h.c.IsAsleep(context.Background(), m.TargetID) {
		t.Fatal("ready machine reported asleep")
	}
	h.sleepNow(m.ID)
	if !h.c.IsAsleep(context.Background(), m.TargetID) {
		t.Fatal("sleeping machine reported awake")
	}
}

func TestConcurrentEnsureReadyShareOneWake(t *testing.T) {
	h := newHarness(t, machines.ProviderDocker, dockerCaps, nil)
	m := h.createReady()
	h.sleepNow(m.ID)
	h.prov.mu.Lock()
	h.prov.startDelay = 50 * time.Millisecond
	h.prov.mu.Unlock()

	const n = 6
	var wg sync.WaitGroup
	recs := make([]*stageRecorder, n)
	errs := make([]error, n)
	leases := make([]machines.TurnLease, n)
	for i := 0; i < n; i++ {
		recs[i] = &stageRecorder{}
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			leases[i], errs[i] = h.c.EnsureReady(context.Background(), m.TargetID, "th", "turn", recs[i].fn)
		}(i)
	}
	wg.Wait()
	for i := 0; i < n; i++ {
		if errs[i] != nil {
			t.Fatalf("caller %d: %v", i, errs[i])
		}
		if !contains(recs[i].get(), "ready") {
			t.Fatalf("caller %d stages: %v", i, recs[i].get())
		}
	}
	_, starts, _, _, _, _ := h.prov.snapshot()
	if starts != 1 {
		t.Fatalf("concurrent callers must share one wake, got %d starts", starts)
	}
	if l, _ := h.store.ActiveLeases(context.Background(), m.ID, h.clock.Now()); len(l) != n {
		t.Fatalf("each caller holds its own lease: %d", len(l))
	}
	for _, l := range leases {
		l.Release(context.Background())
	}
}

func TestStateConflictIsDetected(t *testing.T) {
	h := newHarness(t, machines.ProviderDocker, dockerCaps, nil)
	m := h.createReady()
	ctx := context.Background()
	if _, err := h.store.TransitionMachine(ctx, m.ID, m.StateVersion, func(x *machines.Machine) { x.StateReason = "other server" }); err != nil {
		t.Fatal(err)
	}
	// A stale version loses the race.
	if _, err := h.c.transition(ctx, m, func(x *machines.Machine) { x.State = machines.StateError }); !errors.Is(err, machines.ErrStateConflict) {
		t.Fatalf("stale transition: %v", err)
	}
	// move re-reads when only non-lifecycle fields changed underneath it.
	out, err := h.c.move(ctx, m, func(x *machines.Machine) { x.StateReason = "mine" })
	if err != nil || out.StateReason != "mine" || out.StateVersion != m.StateVersion+2 {
		t.Fatalf("move after benign conflict: %+v %v", out, err)
	}
	// ...but gives up when the state itself moved.
	if _, err := h.store.TransitionMachine(ctx, m.ID, out.StateVersion, func(x *machines.Machine) { x.State = machines.StateCheckpointing }); err != nil {
		t.Fatal(err)
	}
	if _, err := h.c.move(ctx, out, func(x *machines.Machine) { x.State = machines.StateSleeping }); !errors.Is(err, machines.ErrStateConflict) {
		t.Fatalf("move after a real state change: %v", err)
	}
}

func TestWakeRecreatesOnServerWSChangeOrError(t *testing.T) {
	h := newHarness(t, machines.ProviderDocker, dockerCaps, nil)
	ctx := context.Background()
	m := h.createReady()
	if m.Metadata[metaServerWS] == "" {
		t.Fatalf("expected %s metadata stamped on ready machine, got %+v", metaServerWS, m.Metadata)
	}

	// Sleep, then simulate a server restart that moved the machine listener to a new port.
	h.sleepNow(m.ID)
	h.c.cfg.MachineAddr = "127.0.0.1:59999"
	if _, err := h.c.Wake(ctx, m.ID); err != nil {
		t.Fatalf("Wake after port change: %v", err)
	}
	got := h.waitState(m.ID, machines.StateReady)
	creates, _, _, _, _, _ := h.prov.snapshot()
	lastReq := creates[len(creates)-1]
	if got.Generation != 2 || lastReq.VolumeRef != "vol-"+m.ID {
		t.Fatalf("expected recreate keeping volume on port change: gen=%d req=%+v", got.Generation, lastReq)
	}
	if lastReq.Env["TON618_SERVER_WS"] != h.c.cfg.MachineWSURL() || got.Metadata[metaServerWS] != h.c.cfg.MachineWSURL() {
		t.Fatalf("expected new server WS %q in env/metadata, got env=%q meta=%q", h.c.cfg.MachineWSURL(), lastReq.Env["TON618_SERVER_WS"], got.Metadata[metaServerWS])
	}

	// Simulate an errored machine with a stopped container: waking must recreate on gen+1
	// keeping the volume instead of endlessly restarting the failed container.
	h.sleepNow(m.ID)
	cur := h.machine(m.ID)
	if _, err := h.store.TransitionMachine(ctx, m.ID, cur.StateVersion, func(x *machines.Machine) {
		x.State = machines.StateError
		x.Error = "the machine's daemon did not connect within 10m0s"
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.c.Wake(ctx, m.ID); err != nil {
		t.Fatalf("Wake from error: %v", err)
	}
	got = h.waitState(m.ID, machines.StateReady)
	if got.Generation != 3 || got.Error != "" {
		t.Fatalf("expected gen 3 and cleared error after error recovery wake, got gen=%d err=%q", got.Generation, got.Error)
	}
}
