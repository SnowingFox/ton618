package turn

import (
	"context"
	"errors"
	"slices"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A message to a busy thread is never turned away (TON-381). Everything that writes to a thread, the
// app, `ton threads tell`, chats, automations and timers, comes through SendOrSteer or SteerOrQueue.

// SendOrSteer delivers a message, whatever the thread is doing: the running turn takes it (Steer), an
// idle thread starts a turn with it (Turn), or it waits in the thread's queue and becomes a turn later
// (Queued). Messages arrive in the order they were sent in. It is still an error when the queue is full
// (db.ErrQueueFull) and when the agent never confirmed the message, which may have arrived
// (harness.ErrInputUnknown). A plan is always a turn of its own: it never goes into the running one, it waits
// behind it and stays a plan (TON-535).
func (c *Coordinator) SendOrSteer(ctx context.Context, threadID string, input StartTurnInput) (SendResult, error) {
	// A job, unlike a follow-up, needs a fresh brief and tool environment.
	// Reserve the turn atomically (as for a plan), or wait behind the live one.
	// A person's comment or answer on an issue goes into the running turn, like all that they write.
	if isCaptainDispatch(input.Source) {
		return c.sendInOrder(ctx, threadID, input, c.StartOrHold)
	}
	return c.sendInOrder(ctx, threadID, input, c.steerOrStart)
}

// isIssueDispatch: the turn of a crew that its message started is about the issue that this names, or about none.
func isIssueDispatch(thread protocol.Thread, src *protocol.MessageSource) bool {
	return isCaptainDispatch(src) || (thread.CaptainID != "" && !thread.IsCaptain && src != nil && src.Kind == protocol.MessageSourceIssueComment)
}

// isCaptainDispatch: a captain named the issue (`ton threads tell --issue`). It gets a turn of its own.
func isCaptainDispatch(src *protocol.MessageSource) bool {
	return src != nil && src.Kind == protocol.MessageSourceThread && src.Relation == "captain" && src.IssueCode != ""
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
	input = input.withoutTokens()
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
		if !threadBusy(err) && !errors.Is(err, ErrPlanNeedsIdle) {
			return res, err
		}
	case isPlanInput(input) && c.isRetiring(thread):
		return SendResult{}, ErrThreadRetiring // as without messages before it
	case !isPlanInput(input) && !isCaptainDispatch(input.Source) && c.mayPass(threadID, input, waiting):
		res, err := c.steerActiveOnly(ctx, threadID, input)
		if !threadBusy(err) && !errors.Is(err, ErrNoActiveTurn) {
			return res, err
		}
	}
	return c.enqueue(ctx, qs, thread, input, nil)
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
