package turn

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// A turn whose computer doesn't answer waits for it before its agent starts (TON-518). The chat shows
// "Reconnecting" meanwhile, as for a turn that already runs.
var (
	deviceWaitMax  = 20 * time.Minute // then the turn ends, and its message can be sent again
	deviceWaitLook = time.Second      // how often it looks
)

// deviceConnections is the optional NodeResolver extension (satisfied by *node.NodeHub) that knows how a computer's
// connection is doing.
type deviceConnections interface {
	// Answers asks a connected computer for a sign of life. A connection that has gone silent is dropped.
	Answers(ctx context.Context, nodeID string) bool
	// Expects reports whether a computer is connected, or lost its connection only a moment ago.
	Expects(nodeID string) bool
}

// deviceAwayError ends a turn as device_offline.
type deviceAwayError struct{ message string }

func (e *deviceAwayError) Error() string { return e.message }

// onDevice: the turn runs on someone's own computer, through its daemon.
func onDevice(t protocol.ExecutionTarget) bool { return t.NodeID != "" && !remoteTarget(t) }

// asksDevice reports whether a turn on t asks its computer for a sign of life before it does anything (deviceReady).
func (c *Coordinator) asksDevice(t protocol.ExecutionTarget) bool {
	_, ok := c.nodes.(deviceConnections)
	return ok && onDevice(t)
}

// expectsDevice reports whether a turn may start although its computer is not connected right now.
func (c *Coordinator) expectsDevice(ctx context.Context, thread protocol.Thread, nodeID string) bool {
	conns, ok := c.nodes.(deviceConnections)
	return ok && nodeID != "" && conns.Expects(nodeID) && c.nodeAllowedFor(ctx, thread, nodeID, nil) == nil
}

// deviceReady returns once the turn's computer answers. Before the first answer whatever is sent to the turn is stored
// (storesMessages, set by startTurn): a message kept in memory would be lost if the turn ends without its agent. Later
// questions come after drainPending, when nothing is taken into memory any more, so they store only during a wait.
func (c *Coordinator) deviceReady(ctx context.Context, l *turnLaunch) error {
	if !c.asksDevice(l.tgtCfg) {
		return nil
	}
	conns := c.nodes.(deviceConnections)
	if l.execTarget == nil || !conns.Answers(ctx, l.tgtCfg.NodeID) {
		l.m.storesMessages.Store(true)
		if err := c.waitForDevice(ctx, l, conns); err != nil {
			return err
		}
	}
	l.m.storesMessages.Store(false)
	return nil
}

// startAgent starts the turn's agent. If the connection is lost before the agent can have its prompt, it waits for
// the computer and starts again. An agent that may have begun is never started a second time: a daemon before v0.2.8
// doesn't recognise a repeated start. Newer ones do, and there the start itself waits (node.remoteStream).
func (c *Coordinator) startAgent(ctx context.Context, l *turnLaunch, req harness.TurnRequest, callbacks func() harness.Callbacks) (harness.ActiveTurn, error) {
	conns, ok := c.nodes.(deviceConnections)
	if err := c.deviceReady(ctx, l); err != nil { // preparing the turn may have taken minutes
		return nil, err
	}
	for {
		active, err := l.runner.StartTurn(ctx, l.execTarget, forAgent(req, l.m.projectVars), callbacks())
		switch {
		case err == nil || ctx.Err() != nil || !ok || !onDevice(l.tgtCfg) || !errors.Is(err, target.ErrConnectionLost):
			return active, err
		case errors.Is(err, harness.ErrMayHaveBegun):
			return nil, &deviceAwayError{DeviceLabel(l.tgtCfg.Name) + " lost its connection just as the agent was starting, so it may or may not have begun. Check the result, then send a message to continue."}
		}
		l.m.storesMessages.Store(true)
		if err := c.waitForDevice(ctx, l, conns); err != nil {
			return nil, err
		}
		l.m.storesMessages.Store(false)
	}
}

// waitForDevice waits until the computer is connected and answers, and points the turn at its new connection.
func (c *Coordinator) waitForDevice(ctx context.Context, l *turnLaunch, conns deviceConnections) error {
	m, nodeID, began := l.m, l.tgtCfg.NodeID, time.Now()
	log.Printf("turn %s (thread %s): device %s does not answer, the turn waits for it", m.turnID, m.threadID, nodeID)
	c.cfgMu.RLock()
	delay := c.reconnectNotice
	c.cfgMu.RUnlock()
	m.device.set(true, delay, m.showDeviceState)
	defer func() {
		m.device.set(false, 0, func() {})
		m.showDeviceState() // now, not beside the turn: a short one could end before the chat says that the computer is back
	}()
	look := time.NewTicker(deviceWaitLook)
	defer look.Stop()
	for {
		if c.startsNoTurns(ctx) {
			return m.endWithServer()
		}
		answers := conns.Answers(ctx, nodeID)
		rt, err := c.resolveThreadNode(ctx, l.thread, nodeID)
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case errors.Is(err, ErrNodeNotAllowed):
			return err
		case err == nil && answers:
			tgt, err := rt.Target(l.tgtCfg)
			if err != nil {
				return fmt.Errorf("build execution target %s: %w", l.tgtCfg.ID, err)
			}
			if err := c.checkWaitingSender(ctx, *l); err != nil {
				return err
			}
			l.execTarget = tgt
			m.device.forgetLoss()
			log.Printf("turn %s (thread %s): device %s is back after %s", m.turnID, m.threadID, nodeID, time.Since(began).Round(time.Second))
			return nil
		case !conns.Expects(nodeID) || time.Since(began) >= deviceWaitMax:
			return &deviceAwayError{DeviceLabel(l.tgtCfg.Name) + " went offline before the agent started. Send again once it's back online."}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-look.C:
		}
	}
}

// failBeforeAgent ends a turn whose agent did not start, or may not have.
func (c *Coordinator) failBeforeAgent(ctx context.Context, l turnLaunch, err error) {
	if ctx.Err() != nil {
		c.failLaunch(l, "", nil)
		return
	}
	for _, lost := range []error{node.ErrDeviceAway, node.ErrStreamLost, node.ErrOutcomeUnknown, node.ErrDeviceRevoked} {
		if !errors.Is(err, lost) {
			continue
		}
		if res, ok := l.m.deviceLoss(l.tgtCfg.Name, remoteTarget(l.tgtCfg)); ok {
			c.failLaunch(l, res.Code, errors.New(res.Message))
			return
		}
	}
	var away *deviceAwayError
	var denied *gitAccessError // whoever sent it lost access while the turn waited
	var unknown *harness.UnknownModelError
	switch {
	case errors.As(err, &unknown):
		rerr := RouteMismatch(unknown.Error())
		c.failLaunch(l, rerr.Code, rerr)
	case errors.As(err, &away):
		c.failLaunch(l, ErrorCodeDeviceOffline, away)
	case errors.As(err, &denied):
		c.failLaunch(l, "start_turn_failed", denied)
	default:
		err = fmt.Errorf("start harness turn: %w", err)
		c.failLaunch(l, classifyLaunchFailure(l.tgtCfg.MachineID != "", "start_turn_failed", err), err)
	}
}
