package lifecycle

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/machines"
)

func checkpointHarness(t *testing.T, debounce time.Duration) *harness {
	return newHarness(t, machines.ProviderDocker, dockerCaps, func(p *machines.Policy) {
		p.CheckpointDebounce = debounce
	})
}

func (h *harness) captureReasons() []string {
	h.cps.mu.Lock()
	defer h.cps.mu.Unlock()
	var out []string
	for _, cp := range h.cps.all {
		out = append(out, cp.Reason)
	}
	return out
}

func TestScheduleCheckpointDebounces(t *testing.T) {
	h := checkpointHarness(t, 80*time.Millisecond)
	m := h.createReady()

	// Two completed turns inside the debounce window → one capture.
	h.c.ScheduleCheckpoint(m.ID)
	time.Sleep(30 * time.Millisecond)
	h.c.ScheduleCheckpoint(m.ID)
	if n, _ := h.cps.counts(); n != 0 {
		t.Fatalf("captured before the debounce window ended: %d", n)
	}
	h.waitFor("the debounced capture", func() bool { n, _ := h.cps.counts(); return n == 1 })
	h.waitFor("the capture flight to end", func() bool { return !h.c.busy(m.ID) && !h.c.pendingCheckpoint(m.ID) })
	time.Sleep(150 * time.Millisecond)
	if n, _ := h.cps.counts(); n != 1 {
		t.Fatalf("captures = %d, want 1", n)
	}
	if got := h.captureReasons(); len(got) != 1 || got[0] != machines.CheckpointReasonTurn {
		t.Fatalf("reasons = %v", got)
	}
	if got := h.machine(m.ID); got.LastCheckpointID != "cp-1" {
		t.Fatalf("last checkpoint = %q", got.LastCheckpointID)
	}
	// The capture ran under a checkpoint lease, released afterwards.
	h.store.mu.Lock()
	var ckptLeases, active int
	for _, l := range h.store.leases {
		if l.MachineID == m.ID && l.Kind == machines.LeaseCheckpoint {
			ckptLeases++
			if l.ReleasedAt == nil {
				active++
			}
		}
	}
	h.store.mu.Unlock()
	if ckptLeases != 1 || active != 0 {
		t.Fatalf("checkpoint leases = %d (active %d)", ckptLeases, active)
	}

	// A later turn schedules again → a second capture.
	h.c.ScheduleCheckpoint(m.ID)
	h.waitFor("the second capture", func() bool { n, _ := h.cps.counts(); return n == 2 })
}

func TestScheduleCheckpointSkipsBusyAndAsleepMachines(t *testing.T) {
	h := checkpointHarness(t, 20*time.Millisecond)
	m := h.createReady()

	// A turn holds the machine: the scheduled capture is skipped (that turn schedules its own).
	lease, err := h.c.AcquireRunLease(context.Background(), m.ID, "turn-2")
	if err != nil {
		t.Fatal(err)
	}
	h.c.ScheduleCheckpoint(m.ID)
	h.waitFor("the timer to fire", func() bool { return !h.c.pendingCheckpoint(m.ID) && !h.c.busy(m.ID) })
	time.Sleep(60 * time.Millisecond)
	if n, _ := h.cps.counts(); n != 0 {
		t.Fatalf("captured while a turn held the machine: %d", n)
	}
	lease.Release(context.Background())

	// Asleep (its sleep captured already): nothing more.
	h.sleepNow(m.ID)
	before, _ := h.cps.counts()
	h.c.ScheduleCheckpoint(m.ID)
	h.waitFor("the timer to fire", func() bool { return !h.c.pendingCheckpoint(m.ID) && !h.c.busy(m.ID) })
	time.Sleep(60 * time.Millisecond)
	if n, _ := h.cps.counts(); n != before {
		t.Fatalf("captured a sleeping machine: %d → %d", before, n)
	}
	if got := h.captureReasons(); len(got) != 1 || got[0] != machines.CheckpointReasonSleep {
		t.Fatalf("reasons = %v (a manual sleep captures with reason sleep)", got)
	}
}

func TestScheduleCheckpointCancelledByStop(t *testing.T) {
	h := checkpointHarness(t, 50*time.Millisecond)
	m := h.createReady()
	h.c.ScheduleCheckpoint(m.ID)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	h.c.Stop(ctx)
	time.Sleep(120 * time.Millisecond)
	if n, _ := h.cps.counts(); n != 0 || h.c.pendingCheckpoint(m.ID) {
		t.Fatalf("capture after Stop: %d", n)
	}
	h.c.ScheduleCheckpoint(m.ID) // after Stop: ignored
	if h.c.pendingCheckpoint(m.ID) {
		t.Fatal("scheduled after Stop")
	}
}

func TestIdleSleepCapturesWithIdleReason(t *testing.T) {
	h := checkpointHarness(t, time.Hour)
	m := h.createReady()
	if err := h.c.sleepOp(context.Background(), m.ID, "idle", false); err != nil {
		t.Fatal(err)
	}
	if got := h.captureReasons(); len(got) != 1 || got[0] != machines.CheckpointReasonSleep {
		t.Fatalf("non-idle sleep reasons = %v", got)
	}
	m2 := h.createReady()
	h.clock.Advance(time.Hour)
	if err := h.c.sleepOp(context.Background(), m2.ID, "idle", true); err != nil {
		t.Fatal(err)
	}
	if got := h.captureReasons(); len(got) != 2 || got[1] != machines.CheckpointReasonIdle {
		t.Fatalf("idle sleep reasons = %v", got)
	}
}

// retentionCheckpoints adds machines.CheckpointRetention to the fake checkpoint service.
type retentionCheckpoints struct {
	*fakeCheckpoints
	mu   sync.Mutex
	runs []time.Duration
}

func (r *retentionCheckpoints) RunRetention(_ context.Context, _ time.Time, ttl time.Duration) machines.CheckpointRetentionResult {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.runs = append(r.runs, ttl)
	return machines.CheckpointRetentionResult{Expired: 1}
}

func TestCheckpointRetentionUsesPolicyTTL(t *testing.T) {
	h := newHarness(t, machines.ProviderDocker, dockerCaps, func(p *machines.Policy) { p.CheckpointTTL = 3 * time.Hour })
	// Without the capability nothing runs.
	h.c.checkpointRetention(context.Background())

	rc := &retentionCheckpoints{fakeCheckpoints: h.cps}
	h.c.cps = rc
	h.c.checkpointRetention(context.Background())
	rc.mu.Lock()
	defer rc.mu.Unlock()
	if len(rc.runs) != 1 || rc.runs[0] != 3*time.Hour {
		t.Fatalf("retention runs = %v", rc.runs)
	}
	if v := h.c.Config(context.Background(), "").Policy.CheckpointTTLSeconds; v != int64((3 * time.Hour).Seconds()) {
		t.Fatalf("policy checkpointTtlSeconds = %d", v)
	}
}
