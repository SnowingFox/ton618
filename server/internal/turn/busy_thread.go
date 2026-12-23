package turn

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A message to a busy thread is never turned away (TON-381). Everything that writes to a thread, the
// app, `ton threads tell`, chats, automations and timers, comes through SendOrSteer or SteerOrQueue.

// SendOrSteer delivers a message, whatever the thread is doing: the running turn takes it (Steer), an
// idle thread starts a turn with it (Turn), or it waits in the thread's queue and becomes a turn later
// (Queued). Messages arrive in the order they were sent in. It is still an error when the queue is full
// (db.ErrQueueFull), when the agent never confirmed the message, which may have arrived
// (harness.ErrInputUnknown), and when a plan is asked for while a turn runs (ErrPlanNeedsIdle).
func (c *Coordinator) SendOrSteer(ctx context.Context, threadID string, input StartTurnInput) (SendResult, error) {
	return c.sendInOrder(ctx, threadID, input, c.steerOrStart)
}

// SteerOrQueue is SendOrSteer that never starts a turn: ErrNoActiveTurn when none runs and nothing waits.
func (c *Coordinator) SteerOrQueue(ctx context.Context, threadID string, input StartTurnInput) (SendResult, error) {
	return c.sendInOrder(ctx, threadID, input, c.steerActiveOnly)
}

func (c *Coordinator) sendInOrder(ctx context.Context, threadID string, input StartTurnInput, deliver func(context.Context, string, StartTurnInput) (SendResult, error)) (SendResult, error) {
	qs, ok := c.queueStore()
	if !ok {
		return deliver(ctx, threadID, input)
	}
	thread, err := c.store.GetThread(ctx, threadID)
	if err != nil {
		return SendResult{}, err
	}
	if err := c.checkSenderDevice(ctx, thread, input); err != nil {
		return SendResult{}, err
	}
	// Recorded before it can be queued: an agent's CLI call carries the person's identity but must keep
	// its thread, so the queue never runs it as that person (TON-332).
	input.Source = sendSource(ctx, input)
	unlock, err := lockThreadQueue(ctx, threadID)
	if err != nil {
		return SendResult{}, err
	}
	defer unlock()
	waiting, err := waitingMessages(ctx, qs, threadID)
	if err != nil {
		return SendResult{}, err
	}
	switch {
	case len(waiting) == 0:
		res, err := deliver(ctx, threadID, input)
		if !threadBusy(err) || isPlanInput(input) {
			return res, err
		}
	case isPlanInput(input):
		// It is never stored for later, except by a hold.
		if held, err := c.mustWait(ctx, threadID); err != nil {
			return SendResult{}, err
		} else if !held {
			return SendResult{}, ErrPlanNeedsIdle
		}
		return c.startPlanTurn(ctx, threadID, input)
	case c.mayPass(threadID, input.UserID, waiting):
		res, err := c.steerActiveOnly(ctx, threadID, input)
		if !threadBusy(err) && !errors.Is(err, ErrNoActiveTurn) {
			return res, err
		}
	}
	return c.enqueue(ctx, qs, thread, input)
}

// threadBusy: the thread's turn certainly did not take the message, and goes on.
func threadBusy(err error) bool {
	return errors.Is(err, harness.ErrInputRefused) || (errors.Is(err, ErrTurnAlreadyActive) && !errors.Is(err, ErrThreadRetiring))
}

// waitingMessages are the queued messages that will still start by themselves: not the ones that could not
// start, nor the ones behind a cut run, which wait for a person (TON-374).
func waitingMessages(ctx context.Context, qs WorkstreamQueueStore, threadID string) ([]protocol.QueuedMessage, error) {
	list, err := qs.ListThreadQueuedMessages(ctx, threadID)
	return slices.DeleteFunc(list, func(q protocol.QueuedMessage) bool { return q.StartError != "" || q.AfterCut != "" }), err
}

// mayPass: the running turn acts for the sender and only other people's messages wait. Theirs need a
// turn of their own anyway, so the sender can go on adding to this one.
func (c *Coordinator) mayPass(threadID, sender string, waiting []protocol.QueuedMessage) bool {
	sender = strings.TrimSpace(sender)
	return sender != "" && c.turnActsAs(threadID, sender) && !slices.ContainsFunc(waiting, func(q protocol.QueuedMessage) bool {
		return q.SenderUserID == sender || q.SenderUserID == ""
	})
}

func (c *Coordinator) canQueue() bool {
	_, ok := c.queueStore()
	return ok
}

// neverTakesInput: the agent runs in a mode without input (codex exec, opencode run).
func (c *Coordinator) neverTakesInput(threadID string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	m := c.active[threadID]
	if m == nil || m.active == nil {
		return false
	}
	_, ok := m.active.(harness.SteerableTurn)
	return !ok
}
