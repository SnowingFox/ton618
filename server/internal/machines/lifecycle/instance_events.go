package lifecycle

import (
	"context"
	"time"

	"github.com/SnowingFox/ton618/server/internal/machines"
)

var _ machines.InstanceEventSink = (*Controller)(nil)

// OnInstanceDown implements machines.InstanceEventSink: a provider reported that the instance
// of machineID stopped running (agent37: failed, stopped, force-slept or deleted). It starts the
// same recovery the reconciler runs for a ready machine whose daemon is gone (an opRecover
// flight through the wake path), without waiting out the reconciler's grace.
//
// Events are untrusted as to order (agent37 delivers them out of order and retries them), so
// they are only acted on when they still describe the present: the machine is ready, no other
// operation is in flight, the event's generation is the current one (0 = unknown, accepted),
// and the provider confirms the current instance is not running. Anything else is ignored; a
// machine in any other state is being driven by ton618 itself (its own sleeps and wakes emit
// the same statuses). It returns at once; the check and the recovery run in the flight.
func (c *Controller) OnInstanceDown(machineID string, generation int64, reason string) {
	if machineID == "" || c.runCtx.Err() != nil {
		return
	}
	ctx, cancel := context.WithTimeout(c.runCtx, 3*time.Second)
	m, err := c.get(ctx, machineID)
	cancel()
	if err != nil || !c.instanceDownApplies(m, generation) || c.busy(machineID) {
		return
	}
	// Confirm off the webhook goroutine, then recover through the crash-loop breaker like a
	// lost daemon (recovery.go), so a sandbox that keeps dying stops being restarted.
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		ctx, cancel := context.WithTimeout(c.runCtx, time.Minute)
		defer cancel()
		m, err := c.get(ctx, machineID)
		if err != nil || !c.instanceDownApplies(m, generation) || c.busy(machineID) {
			return
		}
		st, down := c.confirmInstanceDown(ctx, m)
		if !down {
			return
		}
		// Same repair event as the reconciler's lost-daemon recovery, tagged with its source.
		c.event(evReconcilerRecover, m, "warn", map[string]any{
			"reason": reason, "generation": m.Generation, "source": "provider_event",
		})
		// The daemon's socket may not have noticed yet; the wake path skips a connected node.
		c.nodes.Disconnect(machines.NodeIDFor(m.ID))
		if st.Detail == "" {
			st.Detail = reason
		}
		c.recoverAuto(c.runCtx, m, st, "provider_event")
	}()
}

// instanceDownApplies reports whether a down event of generation is about m as it is now.
func (c *Controller) instanceDownApplies(m machines.Machine, generation int64) bool {
	if m.State != machines.StateReady {
		return false
	}
	return generation <= 0 || generation == m.Generation
}

// confirmInstanceDown asks the provider whether the machine's current instance is really not
// running, returning what it reported. When the provider cannot be asked, the (signed) event is
// trusted.
func (c *Controller) confirmInstanceDown(ctx context.Context, m machines.Machine) (machines.InstanceStatus, bool) {
	prov, err := c.reg.Get(m.Provider)
	if err != nil {
		return machines.InstanceStatus{}, false
	}
	cur, ok := c.currentInstance(ctx, m.ID)
	if !ok || instanceGone(cur) {
		return machines.InstanceStatus{State: machines.InstanceMissing}, true
	}
	ictx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	st, err := prov.Inspect(ictx, cur)
	if err != nil {
		c.log.Printf("machines: inspect %s after a provider down event: %v (trusting the event)", m.ID, err)
		return machines.InstanceStatus{State: machines.InstanceFailed}, true
	}
	return st, st.State != machines.InstanceRunning && st.State != machines.InstanceCreating
}
