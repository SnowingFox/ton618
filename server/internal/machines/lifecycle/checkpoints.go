package lifecycle

import (
	"context"
	"errors"
	"time"

	"github.com/SnowingFox/ton618/server/internal/machines"
)

// Thread checkpoints driven by the controller (docs/machines/PLAN.md "Checkpoint storage
// (R2)"). A thread's checkpoint is captured:
//
//   - on every sleep (sleepOp, reason idle or sleep), before the instance stops;
//   - after a completed turn (ScheduleCheckpoint, reason turn), debounced per machine by
//     Policy.CheckpointDebounce so a burst of turns writes one checkpoint;
//   - never right before reclaimOp deletes a sleeping disk: the sandbox is asleep then (no
//     daemon to run the capture script), and the capture at sleep time already holds the
//     disk's last state, because nothing runs on a sleeping sandbox.
//
// Unchanged content writes nothing (the checkpoint service compares content hashes).

var (
	_ machines.CheckpointScheduler = (*Controller)(nil)
	_ machines.Gate                = (*Controller)(nil)
)

// checkpointRetentionEvery is how often the controller runs checkpoint retention.
const checkpointRetentionEvery = time.Hour

// sleepCaptureReason is the checkpoint reason of the capture before a sleep.
func sleepCaptureReason(idle bool) string {
	if idle {
		return machines.CheckpointReasonIdle
	}
	return machines.CheckpointReasonSleep
}

// ScheduleCheckpoint implements machines.CheckpointScheduler: it (re)starts the machine's
// debounce timer. When the timer fires, the thread's checkpoint is captured under a checkpoint
// lease (idle sleep on any server waits for it) if the machine is still ready and connected
// and no turn, boot, prebuild or other capture holds it. It is not a flight on purpose: a
// message sent during the capture starts its turn at once instead of waiting for the capture.
// A held machine is skipped (the turn holding it schedules its own capture when it completes,
// and every sleep captures). A wake, sleep or delete in flight retries after one more debounce
// window.
func (c *Controller) ScheduleCheckpoint(machineID string) {
	if machineID == "" || c.runCtx.Err() != nil {
		return
	}
	if _, noop := c.cps.(machines.NoopCheckpoints); noop {
		return
	}
	d := c.policy.CheckpointDebounce
	if d <= 0 {
		d = 30 * time.Second
	}
	c.ckptMu.Lock()
	defer c.ckptMu.Unlock()
	if c.ckptTimers == nil {
		c.ckptTimers = map[string]*time.Timer{}
	}
	if t := c.ckptTimers[machineID]; t != nil {
		t.Stop()
	}
	var t *time.Timer
	t = time.AfterFunc(d, func() {
		// wg.Add happens under ckptMu after checking runCtx, which orders it with Stop (cancel,
		// then stopCheckpointTimers takes ckptMu, then wg.Wait).
		c.ckptMu.Lock()
		if c.ckptTimers[machineID] != t {
			c.ckptMu.Unlock()
			return
		}
		delete(c.ckptTimers, machineID)
		if c.runCtx.Err() != nil {
			c.ckptMu.Unlock()
			return
		}
		c.wg.Add(1)
		c.ckptMu.Unlock()
		defer c.wg.Done()
		c.scheduledCheckpoint(machineID)
	})
	c.ckptTimers[machineID] = t
}

// pendingCheckpoint reports whether a debounced checkpoint is scheduled for the machine.
func (c *Controller) pendingCheckpoint(machineID string) bool {
	c.ckptMu.Lock()
	defer c.ckptMu.Unlock()
	return c.ckptTimers[machineID] != nil
}

var (
	// errCheckpointBusy means a lease held the machine when its scheduled checkpoint was due.
	errCheckpointBusy = errors.New("machine is busy")
	// errCheckpointInFlight means a wake, sleep or delete was running on the machine.
	errCheckpointInFlight = errors.New("machine operation in flight")
)

func (c *Controller) scheduledCheckpoint(machineID string) {
	ctx, cancel := context.WithTimeout(c.runCtx, 30*time.Minute)
	defer cancel()
	err := c.captureAfterTurn(ctx, machineID)
	switch {
	case err == nil, ctx.Err() != nil, errors.Is(err, errCheckpointBusy), errors.Is(err, ErrNotReady), isNotFound(err):
	case errors.Is(err, errCheckpointInFlight):
		// A sleep captures on its own and leaves the machine not ready, which ends the retries.
		c.ScheduleCheckpoint(machineID)
	default:
		c.log.Printf("machines: checkpoint %s after turn: %v", machineID, err)
	}
}

// captureAfterTurn captures the thread checkpoint of an idle, ready machine under a checkpoint
// lease.
func (c *Controller) captureAfterTurn(ctx context.Context, id string) error {
	m, err := c.get(ctx, id)
	if err != nil {
		return err
	}
	if m.State != machines.StateReady || !c.connected(m) {
		return ErrNotReady
	}
	if c.busy(id) {
		return errCheckpointInFlight
	}
	if err := c.checkNotBusy(ctx, id); err != nil {
		if errors.Is(err, ErrMachineBusy) {
			return errCheckpointBusy
		}
		return err
	}
	release := c.holdLease(ctx, m, machines.LeaseCheckpoint, machines.CheckpointReasonTurn, 30*time.Minute)
	defer release()
	cp, err := c.cps.Capture(ctx, m, machines.CheckpointReasonTurn)
	if err != nil {
		return err
	}
	if cp.ID != m.LastCheckpointID {
		c.recordCheckpoint(ctx, id, cp)
		c.publish(ctx, id)
	}
	return nil
}

// stopCheckpointTimers cancels pending debounced checkpoints (Stop).
func (c *Controller) stopCheckpointTimers() {
	c.ckptMu.Lock()
	defer c.ckptMu.Unlock()
	for id, t := range c.ckptTimers {
		t.Stop()
		delete(c.ckptTimers, id)
	}
}

// checkpointRetention runs the checkpoint service's retention (hourly, with the reconciler)
// when the service implements machines.CheckpointRetention.
func (c *Controller) checkpointRetention(ctx context.Context) {
	r, ok := c.cps.(machines.CheckpointRetention)
	if !ok {
		return
	}
	ttl := c.policy.CheckpointTTL
	if ttl <= 0 {
		ttl = machines.DefaultPolicy().CheckpointTTL
	}
	res := r.RunRetention(ctx, c.now(), ttl)
	if res.Expired > 0 || res.Superseded > 0 || res.Orphans > 0 || len(res.Errors) > 0 {
		c.log.Printf("machines: checkpoint retention: %d expired, %d superseded objects, %d orphans deleted (sweep %v), %d errors %v",
			res.Expired, res.Superseded, res.Orphans, res.Swept, len(res.Errors), res.Errors)
	}
}
