package lifecycle

import (
	"context"
	"errors"
	"fmt"

	"github.com/SnowingFox/ton618/server/internal/machines"
)

var _ machines.Gate = (*Controller)(nil)

// Gate returns the controller as the turn coordinator's machines.Gate.
func (c *Controller) Gate() machines.Gate { return c }

// EnsureReady implements machines.Gate. It takes the turn's agent_run lease first (so idle
// sleep cannot start once the turn has arrived), then joins or starts the machine's wake and
// waits for it, at most Policy.WakeTimeout. Concurrent callers share one wake and all see its
// progress stages. The wake runs detached from ctx's cancellation but inherits its trace.
//
// A new turn is user intent: it clears the crash-loop breaker and wakes a machine the breaker
// stopped (once per call). The same turn asking again (its mid-turn recovery) does not, and
// gets machines.ErrCrashLoop while the machine is stopped by the breaker. A ready machine
// whose daemon dropped is recovered as an automatic recovery (counted by the breaker).
func (c *Controller) EnsureReady(ctx context.Context, targetID, threadID, turnID string, progress machines.ProgressFunc) (machines.TurnLease, error) {
	m, err := c.store.GetMachineByTarget(ctx, targetID)
	if isNotFound(err) {
		return nil, machines.ErrNotMachine
	}
	if err != nil {
		return nil, err
	}
	if m.State == machines.StateDeleted || m.State == machines.StateDeleting {
		return nil, machines.ErrDeleted
	}
	if progress == nil {
		progress = func(string, string) {}
	}
	holder := turnID
	if holder == "" {
		holder = threadID
	}
	if c.policy.WakeTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.policy.WakeTimeout)
		defer cancel()
	}
	tl, err := c.AcquireRunLease(ctx, m.ID, holder)
	if err != nil {
		return nil, err
	}
	lease := tl.(*runLease)
	ok := false
	defer func() {
		if !ok {
			lease.Release(context.WithoutCancel(ctx))
		}
	}()
	mayRestart := c.resetCrashLoop(m.ID, holder)
	for {
		if m, err = c.get(ctx, m.ID); err != nil {
			return nil, err
		}
		if m.State == machines.StateDeleted || m.State == machines.StateDeleting {
			return nil, machines.ErrDeleted
		}
		if m.State == machines.StateReady && c.connected(m) {
			lease.setGeneration(m.Generation)
			ok = true
			return lease, nil
		}
		if inCrashLoop(m) && !c.busy(m.ID) {
			if !mayRestart {
				progress("failed", m.Error)
				return nil, crashLoopError(m)
			}
			mayRestart = false // wake it once; if it trips again during this call, give up
		}
		var f *flight
		if m.State == machines.StateReady && !c.busy(m.ID) {
			// The daemon dropped and nothing is recovering it yet: recover it now (or trip the
			// crash-loop breaker). A flight that already finished is re-read, never re-woken.
			st, _ := c.inspectCurrent(ctx, m)
			c.recoverAuto(ctx, m, st, "turn")
			if f = c.currentFlight(m.ID); f == nil {
				continue
			}
		}
		if f == nil {
			f, _ = c.startFlight(ctx, m.ID, opWake, c.wakeFn(m.ID))
		}
		var werr error
		if f.kind == opWake || f.kind == opRecover {
			unsub := f.subscribe(progress)
			werr = f.wait(ctx)
			unsub()
		} else {
			// Saving, hibernating or reclaiming: let it finish, then wake.
			progress("waking", "Waiting for the machine to finish saving…")
			_ = f.wait(ctx)
		}
		if ctx.Err() != nil {
			progress("failed", "Timed out waiting for the machine")
			return nil, fmt.Errorf("machine %s did not become ready: %w", m.ID, ctx.Err())
		}
		switch {
		case werr == nil:
		case errors.Is(werr, errLockedElsewhere):
			if err := sleepCtx(ctx, c.poll); err != nil {
				return nil, err
			}
		default:
			return nil, werr
		}
	}
}

// IsAsleep implements machines.Gate: true for a managed machine that is not ready with its
// daemon connected (gitwatch and target handlers skip it instead of waking it).
func (c *Controller) IsAsleep(ctx context.Context, targetID string) bool {
	m, err := c.store.GetMachineByTarget(ctx, targetID)
	if err != nil {
		return false
	}
	return !(m.State == machines.StateReady && c.connected(m))
}
