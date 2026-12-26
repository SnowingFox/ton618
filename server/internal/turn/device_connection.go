package turn

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A turn outlives its device's connection (TON-374). While the device is away the turn shows
// "Reconnecting", and when its processes are given up it ends with the reason.

// ErrorCodeDeviceOffline: the device the turn ran on went offline mid-turn (TON-144).
const ErrorCodeDeviceOffline = "device_offline"

// DeviceOfflineMessage is the thread copy for a turn whose device dropped mid-turn.
func DeviceOfflineMessage(device string) string {
	return DeviceLabel(device) + " went offline during this turn, so the agent stopped. Send again once it's back online."
}

// reconnectNoticeDelay keeps short drops out of the chat: most are over in a second.
const reconnectNoticeDelay = 2 * time.Second

// lostReasonWindow is how long after its device was given up a failed process is explained by it.
const lostReasonWindow = 30 * time.Second

type deviceConnection struct {
	mu     sync.Mutex
	timer  *time.Timer // runs while the device is away but the chat does not say so yet
	away   bool        // what the chat should show
	lost   error
	lostAt time.Time

	showMu sync.Mutex // one event at a time, in order
	shown  bool
}

// set changes what the chat should show, after delay.
func (d *deviceConnection) set(away bool, delay time.Duration, show func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.timer != nil {
		d.timer.Stop()
		d.timer = nil
	}
	if !away {
		d.away = false
		go show()
		return
	}
	if d.away {
		return
	}
	var t *time.Timer
	t = time.AfterFunc(delay, func() {
		d.mu.Lock()
		current := d.timer == t
		if current {
			d.away, d.timer = true, nil
		}
		d.mu.Unlock()
		if current {
			show()
		}
	})
	d.timer = t
}

// waiting reports whether the turn's device is away right now.
func (d *deviceConnection) waiting() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.away || d.timer != nil
}

// forgetLoss: the turn goes on, so the loss explains nothing that happens to it later.
func (d *deviceConnection) forgetLoss() {
	d.mu.Lock()
	d.lost = nil
	d.mu.Unlock()
}

func (c *Coordinator) turnsOnNode(nodeID string) []*managedTurn {
	if nodeID == "" {
		return nil
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	var out []*managedTurn
	for _, m := range c.active {
		if m != nil && m.runNode == nodeID && m.normalizer != nil {
			out = append(out, m)
		}
	}
	return out
}

// DeviceStreamsHeld is told that a device's running processes wait for its connection (held), or
// go on. It never waits for the database: the device's connection is being set up meanwhile.
func (c *Coordinator) DeviceStreamsHeld(nodeID string, held bool, _ time.Time) {
	c.cfgMu.RLock()
	delay := c.reconnectNotice
	c.cfgMu.RUnlock()
	for _, m := range c.turnsOnNode(nodeID) {
		m.device.set(held, delay, m.showDeviceState)
	}
}

// showDeviceState brings the chat in line with the device's state.
func (m *managedTurn) showDeviceState() {
	d := &m.device
	d.showMu.Lock()
	defer d.showMu.Unlock()
	for {
		d.mu.Lock()
		want := d.away
		d.mu.Unlock()
		if want == d.shown {
			return
		}
		select {
		case <-m.done:
			return
		default:
		}
		_, _ = m.normalizer.Emit(context.Background(), protocol.StreamEvent{Type: "turn_waiting", TurnID: m.turnID, Reconnecting: &want})
		d.shown = want
	}
}

// DeviceStreamsLost is told why a device's processes are about to end.
func (c *Coordinator) DeviceStreamsLost(nodeID string, err error) {
	for _, m := range c.turnsOnNode(nodeID) {
		m.device.mu.Lock()
		m.device.lost, m.device.lostAt = err, time.Now()
		if m.device.timer != nil {
			m.device.timer.Stop()
			m.device.timer = nil
		}
		m.device.mu.Unlock()
	}
}

// deviceLoss explains a turn that failed because its device's processes were given up.
func (m *managedTurn) deviceLoss(device string, cloud bool) (turnFailureResult, bool) {
	m.device.mu.Lock()
	err, at := m.device.lost, m.device.lostAt
	m.device.mu.Unlock()
	if err == nil || time.Since(at) > lostReasonWindow {
		return turnFailureResult{}, false
	}
	if cloud {
		return turnFailureResult{Code: "machine_disconnected", Message: err.Error()}, true
	}
	name := DeviceLabel(device)
	msg := DeviceOfflineMessage(device)
	switch {
	case errors.Is(err, node.ErrDeviceAway):
		msg = name + " stayed offline for too long, so the agent stopped. Send a message to continue once it's back online."
	case errors.Is(err, node.ErrStreamLost):
		msg = "The ton618 daemon on " + name + " stopped or restarted during this turn, so the agent stopped. Send a message to continue."
	case errors.Is(err, node.ErrOutcomeUnknown):
		msg = "The ton618 daemon on " + name + " restarted just as the agent was starting, so it may or may not have begun. Check the result, then send a message to continue."
	case errors.Is(err, node.ErrDeviceRevoked):
		msg = name + " was disconnected from this workspace, so the agent stopped. Pair it again or pick another device to continue."
	}
	return turnFailureResult{Code: ErrorCodeDeviceOffline, Message: msg, Sanitized: true}, true
}
