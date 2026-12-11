package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// Crash recovery: a ready sandbox whose daemon drops is recovered at once when its instance
// died (exited, OOM-killed, missing) and after Policy.DisconnectGrace when the instance still
// runs. Automatic recoveries back off (recoverBackoff) and are capped by a sliding-window
// circuit breaker (Policy.CrashLoopMax in Policy.CrashLoopWindow): past it the machine moves
// to error with StateReason crashLoopReason and nothing recovers it until a new turn
// (EnsureReady), Wake or KeepAwake.

const (
	// evMachineRecover is one automatic recovery: data {attempt, cause, source, generation}.
	evMachineRecover = "machine.recover"
	// evVolumeLost: the sandbox's disk was gone when its instance was recreated.
	evVolumeLost = "machine.volume_lost"
	// crashLoopReason is the StateReason of a machine the crash-loop breaker stopped.
	crashLoopReason = "crash_loop"
	// machineNodePrefix marks daemon nodes of managed machines (machines.NodeIDFor).
	machineNodePrefix = "machine-"
)

// Recovery causes (machine.recover telemetry), read from the provider's instance status.
const (
	causeOOM        = "oom"
	causeExited     = "exited"
	causeMissing    = "missing"
	causeDaemonLost = "daemon_lost"
)

// defaultRecoverBackoff is the delay before the 2nd, 3rd, 4th… automatic recovery within the
// crash-loop window (the first is immediate); the last value repeats.
var defaultRecoverBackoff = []time.Duration{5 * time.Second, 30 * time.Second, 2 * time.Minute}

// watchDisconnects subscribes to daemon disconnects of machine nodes (called from Start).
func (c *Controller) watchDisconnects() {
	c.nodes.AddDisconnectListener(c.onNodeDisconnect)
}

// onNodeDisconnect runs on the hub's goroutine: it only hands machine nodes to
// handleDisconnect in the background.
func (c *Controller) onNodeDisconnect(nodeID string) {
	if !strings.HasPrefix(nodeID, machineNodePrefix) || c.runCtx.Err() != nil {
		return
	}
	id := strings.TrimPrefix(nodeID, machineNodePrefix)
	c.mu.Lock()
	if c.handlingDisconnect[id] {
		c.mu.Unlock()
		return
	}
	c.handlingDisconnect[id] = true
	c.wg.Add(1)
	c.mu.Unlock()
	go func() {
		defer c.wg.Done()
		defer func() {
			c.mu.Lock()
			delete(c.handlingDisconnect, id)
			c.mu.Unlock()
		}()
		c.handleDisconnect(c.runCtx, id)
	}()
}

// handleDisconnect recovers a ready machine whose daemon dropped: at once when its instance is
// dead, after DisconnectGrace when it still runs (and the daemon did not come back). Machines
// with an operation in flight (sleep, delete, a recreate retiring the old generation) dropped
// their daemon on purpose and are left alone.
func (c *Controller) handleDisconnect(ctx context.Context, id string) {
	m, err := c.get(ctx, id)
	if err != nil || m.State != machines.StateReady || c.busy(id) || c.connected(m) {
		return
	}
	st, known := c.inspectCurrent(ctx, m)
	c.event(telemetry.EventNodeDisconnected, m, "warn", map[string]any{
		"nodeId": m.NodeID, "generation": m.Generation, "instance": string(st.State), "detail": st.Detail,
	})
	if !known || !instanceDead(st) {
		if err := sleepCtx(ctx, c.reconnectGrace); err != nil {
			return
		}
		if m, err = c.get(ctx, id); err != nil || m.State != machines.StateReady || c.busy(id) || c.connected(m) {
			return
		}
		st, _ = c.inspectCurrent(ctx, m)
	}
	c.recoverAuto(ctx, m, st, "disconnect")
}

// inspectCurrent asks the provider about the machine's current instance. known is false when
// the provider could not answer (the status is then empty).
func (c *Controller) inspectCurrent(ctx context.Context, m machines.Machine) (st machines.InstanceStatus, known bool) {
	cur, ok := c.currentInstance(ctx, m.ID)
	if !ok || instanceGone(cur) {
		return machines.InstanceStatus{State: machines.InstanceMissing, Detail: "no live instance"}, true
	}
	prov, err := c.reg.Get(m.Provider)
	if err != nil {
		return machines.InstanceStatus{}, false
	}
	ictx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	s, err := prov.Inspect(ictx, cur)
	if err != nil {
		return machines.InstanceStatus{}, false
	}
	return s, true
}

// instanceDead reports whether an instance can no longer run its daemon by itself.
func instanceDead(st machines.InstanceStatus) bool {
	switch st.State {
	case machines.InstanceStopped, machines.InstanceFailed, machines.InstanceMissing, machines.InstanceDestroyed:
		return true
	}
	return false
}

// recoverCause names why a sandbox needs recovering (oom | exited | missing | daemon_lost).
// Docker reports an OOM kill as "… out of memory" in Detail; agent37 as oom_suspected.
func recoverCause(st machines.InstanceStatus) string {
	d := strings.ToLower(st.Detail)
	switch {
	case strings.Contains(d, "out of memory") || strings.Contains(d, "oomkilled") ||
		strings.Contains(d, "oom_suspected") || strings.Contains(d, "oom killed"):
		return causeOOM
	case st.State == machines.InstanceMissing || st.State == machines.InstanceDestroyed:
		return causeMissing
	case st.State == machines.InstanceStopped || st.State == machines.InstanceFailed:
		return causeExited
	}
	return causeDaemonLost
}

// recoverAuto starts an automatic recovery (opRecover) of a ready machine that lost its daemon,
// unless the crash-loop breaker trips: then the machine moves to error (crash_loop) instead.
// Recoveries after the first within the window wait recoverDelay first.
func (c *Controller) recoverAuto(ctx context.Context, m machines.Machine, st machines.InstanceStatus, source string) {
	now := c.now()
	cause := recoverCause(st)
	c.mu.Lock()
	window := c.recentRecoveriesLocked(m.ID, now)
	c.mu.Unlock()
	if limit := c.policy.CrashLoopMax; limit > 0 && len(window) >= limit {
		c.tripCrashLoop(ctx, m, len(window)+1, cause)
		return
	}
	attempt := len(window) + 1
	delay := c.recoverDelay(attempt)
	graceSpent := source != "turn"
	_, started := c.startFlight(ctx, m.ID, opRecover, func(ctx context.Context, f *flight) error {
		f.graceSpent = graceSpent
		if delay > 0 {
			f.progress("recovering", "Restarting the sandbox in "+formatDuration(delay)+"…")
			if err := sleepCtx(ctx, delay); err != nil {
				return err
			}
		}
		return c.wakeOp(ctx, f, m.ID)
	})
	if !started {
		return
	}
	c.mu.Lock()
	c.recoveries[m.ID] = append(c.recentRecoveriesLocked(m.ID, now), now)
	c.mu.Unlock()
	data := map[string]any{"attempt": attempt, "cause": cause, "source": source, "generation": m.Generation}
	if st.Detail != "" {
		data["detail"] = st.Detail
	}
	if delay > 0 {
		data["delayMs"] = delay.Milliseconds()
	}
	c.event(evMachineRecover, m, "warn", data)
	if cause == causeOOM {
		c.event(telemetry.EventMachineOOM, m, "warn", map[string]any{"generation": m.Generation})
	}
}

// recentRecoveriesLocked returns the machine's automatic recoveries inside the crash-loop
// window (older ones are dropped). c.mu must be held.
func (c *Controller) recentRecoveriesLocked(id string, now time.Time) []time.Time {
	all := c.recoveries[id]
	keep := all[:0:0]
	for _, t := range all {
		if c.policy.CrashLoopWindow <= 0 || now.Sub(t) < c.policy.CrashLoopWindow {
			keep = append(keep, t)
		}
	}
	if len(keep) == 0 {
		delete(c.recoveries, id)
	} else {
		c.recoveries[id] = keep
	}
	return keep
}

// recoverDelay is the back-off before automatic recovery attempt n (1-based): none for the
// first, then recoverBackoff in order (its last value repeats).
func (c *Controller) recoverDelay(attempt int) time.Duration {
	if attempt <= 1 || len(c.recoverBackoff) == 0 {
		return 0
	}
	i := attempt - 2
	if i >= len(c.recoverBackoff) {
		i = len(c.recoverBackoff) - 1
	}
	return c.recoverBackoff[i]
}

// tripCrashLoop stops a machine that keeps crashing: it moves to error with StateReason
// crash_loop (its instance is stopped, awake time closed) and stays there until a new turn,
// Wake or KeepAwake.
func (c *Controller) tripCrashLoop(ctx context.Context, m machines.Machine, crashes int, cause string) {
	msg := fmt.Sprintf("The sandbox crashed %d times in %s; send a message to try again", crashes, formatDuration(c.policy.CrashLoopWindow))
	_, started := c.startFlight(ctx, m.ID, opRecover, func(ctx context.Context, _ *flight) error {
		cur, err := c.get(ctx, m.ID)
		if err != nil || cur.State != machines.StateReady || c.connected(cur) {
			return err
		}
		c.failWith(ctx, m.ID, errors.New(msg), crashLoopReason, crashLoopReason)
		return nil
	})
	if started {
		// Not recovered: attempt is the crash that tripped the breaker.
		c.event(evMachineRecover, m, "error", map[string]any{
			"attempt": crashes, "cause": cause, "generation": m.Generation, "crashLoop": true,
		})
	}
}

// inCrashLoop reports whether the breaker stopped the machine.
func inCrashLoop(m machines.Machine) bool {
	return m.State == machines.StateError && m.StateReason == crashLoopReason
}

// resetCrashLoop clears the machine's automatic-recovery history (user intent: a new turn, a
// wake, keep-awake). holder is the turn: the same turn asking again (its mid-turn retry) does
// not reset, so a sandbox that keeps crashing under one turn still trips the breaker. It
// reports whether it reset.
func (c *Controller) resetCrashLoop(id, holder string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if holder != "" && c.crashResetBy[id] == holder {
		return false
	}
	delete(c.recoveries, id)
	if holder == "" {
		delete(c.crashResetBy, id)
	} else {
		c.crashResetBy[id] = holder
	}
	return true
}

// crashLoopError is what EnsureReady returns for a machine the breaker stopped.
func crashLoopError(m machines.Machine) error {
	if msg := strings.TrimSpace(m.Error); msg != "" {
		return fmt.Errorf("%w: %s", machines.ErrCrashLoop, msg)
	}
	return machines.ErrCrashLoop
}

// volumeLost reports whether the provider says a kept volume no longer exists (providers that
// implement machines.VolumeInspector; others always keep it).
func (c *Controller) volumeLost(ctx context.Context, prov machines.Provider, m machines.Machine, cur machines.Instance, volume string) bool {
	vi, ok := prov.(machines.VolumeInspector)
	if !ok || volume == "" {
		return false
	}
	vctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	exists, err := vi.VolumeExists(vctx, volume, poolNode(prov, cur.ProviderRef, m.PoolNodeID))
	if err != nil {
		c.log.Printf("machines: inspect volume %s of %s: %v (keeping it)", volume, m.ID, err)
		return false
	}
	if !exists {
		c.log.Printf("machines: volume %s of %s is gone; recreating from the snapshot and checkpoint", volume, m.ID)
		c.event(evVolumeLost, m, "warn", map[string]any{"volumeRef": volume, "generation": m.Generation})
	}
	return !exists
}

// formatDuration renders d with seconds always present: "45s", "10m 0s", "1h 0m 5s",
// "2d 3h 4m 5s".
func formatDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	s := int64(d.Round(time.Second) / time.Second)
	days, s := s/86400, s%86400
	h, s := s/3600, s%3600
	m, s := s/60, s%60
	switch {
	case days > 0:
		return fmt.Sprintf("%dd %dh %dm %ds", days, h, m, s)
	case h > 0:
		return fmt.Sprintf("%dh %dm %ds", h, m, s)
	case m > 0:
		return fmt.Sprintf("%dm %ds", m, s)
	}
	return fmt.Sprintf("%ds", s)
}
