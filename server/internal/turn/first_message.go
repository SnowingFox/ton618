package turn

import (
	"context"
	"errors"
)

// ErrComputerOffline: the thread's computer is not connected, and nobody expects it back in a moment. The text reads on
// after "node <id>".
var ErrComputerOffline = errors.New("is offline")

// StartOrKeep is StartOrHold for the first message of a new thread (TON-543). Its sender lets go of the text when the
// thread is there, so while the computer is offline it waits in the thread's queue (offline) instead of being refused. An
// error means that it is not stored, except db.ErrCommitUnknown: then nobody knows.
func (c *Coordinator) StartOrKeep(ctx context.Context, threadID string, input StartTurnInput) (res SendResult, offline bool, err error) {
	res, err = c.StartOrHold(ctx, threadID, input)
	qs, canQueue := c.queueStore()
	if !errors.Is(err, ErrComputerOffline) || !canQueue {
		return res, false, err
	}
	thread, err := c.store.GetThread(ctx, threadID)
	if err != nil {
		return SendResult{}, false, err
	}
	res, err = c.enqueue(ctx, qs, thread, input)
	return res, err == nil, err
}
