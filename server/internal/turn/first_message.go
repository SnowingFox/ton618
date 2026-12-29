package turn

import (
	"context"
	"errors"

	"github.com/SnowingFox/ton618/server/internal/db"
)

// ErrComputerOffline: the thread's computer is not connected, and nobody expects it back in a moment. The text reads on
// after "node <id>".
var ErrComputerOffline = errors.New("is offline")

// Kept is why StartOrKeep stored a message instead of starting it.
type Kept string

const (
	KeptOffline Kept = "offline" // the thread's computer is offline
	KeptBehind  Kept = "behind"  // somebody else's message was faster, and its turn runs
)

// StartOrKeep is StartOrHold for the first message of a new thread (TON-543). Its sender lets go of the text when the
// thread is there, so while the computer is offline, or a turn of somebody else runs there already, it waits in the
// thread's queue instead of being refused. An error means that it is not stored, except db.ErrCommitUnknown: then nobody
// knows.
func (c *Coordinator) StartOrKeep(ctx context.Context, threadID string, input StartTurnInput) (res SendResult, why Kept, err error) {
	res, err = c.StartOrHold(ctx, threadID, input)
	switch {
	case errors.Is(err, ErrComputerOffline):
		why = KeptOffline
	case threadBusy(err), errors.Is(err, db.ErrThreadBusy):
		why = KeptBehind
	default:
		return res, "", err
	}
	qs, ok := c.queueStore()
	if !ok {
		return res, "", err
	}
	thread, gerr := c.store.GetThread(ctx, threadID)
	if gerr != nil {
		return SendResult{}, "", gerr
	}
	res, err = c.enqueue(ctx, qs, thread, input, err)
	return res, why, err
}
