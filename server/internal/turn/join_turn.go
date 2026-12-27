package turn

import (
	"context"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// startWait is how long a message waits, in all, for a turn that is still being started. Then it goes into the queue.
const startWait = time.Minute

// turnState is what a thread's turn does with a message.
type turnState int

const (
	noTurn         turnState = iota
	turnStarts               // it is still being started: it takes messages soon
	turnClosed               // it takes none, or no more
	turnTakesInput           // it takes them now
)

// offerToTurn gives the message to the thread's turn, if that takes it: a turn that prepares keeps it for its prompt,
// one that runs is steered. A turn that is still being started is waited for until wait ends (TON-521). Without a receipt,
// state says why; the error is ErrNoActiveTurn when the turn ended or closed its input meanwhile.
func (c *Coordinator) offerToTurn(wait, steerCtx context.Context, threadID string, input StartTurnInput) (*protocol.SteerReceipt, turnState, error) {
	for {
		if err := c.checkTurnJoin(threadID, input.UserID, input.CausedBy); err != nil {
			return nil, turnClosed, err // another member's turn started meanwhile
		}
		if c.refusesReadNow(threadID, input.Intent) {
			return nil, turnClosed, ErrTurnAlreadyActive
		}
		c.waitUntilOpen(wait, threadID)
		receipt, ok, err := c.queueWhilePreparing(steerCtx, threadID, input.UserID, input.Message, input.Attachments, input.Source, input.Intent, input.ReplyTo)
		if err != nil {
			return nil, turnStarts, err
		}
		if ok {
			return &receipt, turnStarts, nil
		}
		state := c.lookForTurn(wait, threadID)
		if state == turnTakesInput {
			receipt, err := c.SteerTurnFrom(steerCtx, threadID, input.Message, input.Attachments, input.Source)
			if err != nil {
				return nil, state, err
			}
			if !input.AutoWake && c.crewWaker != nil {
				c.crewWaker.ResetBot(threadID)
			}
			return &receipt, state, nil
		}
		if state != turnStarts || wait.Err() != nil {
			return nil, state, nil
		}
	}
}

// waitUntilOpen waits until the thread's turn takes messages for the first time, or is given up.
func (c *Coordinator) waitUntilOpen(ctx context.Context, threadID string) {
	c.mu.RLock()
	m := c.active[threadID]
	c.mu.RUnlock()
	if m == nil || m.opened == nil {
		return
	}
	select {
	case <-m.opened:
	case <-ctx.Done():
	}
}

// canSteer reports whether threadID has a live harness turn that accepts steering input.
func (c *Coordinator) canSteer(ctx context.Context, threadID string) bool {
	return c.lookForTurn(ctx, threadID) == turnTakesInput
}

// lookForTurn reports what the thread's turn does with a message, after it waited for its launch (launchWait at most).
// The answer comes from one look: with two questions, whether it takes messages and whether it runs, a turn that starts
// in between seems to be one that is ending (TON-461).
func (c *Coordinator) lookForTurn(ctx context.Context, threadID string) turnState {
	m, active := c.liveTurn(ctx, threadID)
	if active == nil {
		if p := c.peerProxy(); p != nil && p.ActiveTurnID(threadID) != "" {
			return turnTakesInput
		}
		if m == nil {
			return noTurn
		}
		if m.launching() {
			return turnStarts
		}
		if active = c.harnessTurn(m); active == nil { // it can have started just after the wait
			return turnClosed
		}
	}
	if _, ok := active.(harness.SteerableTurn); !ok {
		return turnClosed
	}
	if in, ok := active.(harness.InputStateReporter); ok && !in.AcceptsInput() {
		return turnClosed
	}
	return turnTakesInput
}
