package turn

import (
	"context"
	"errors"
	"slices"
	"sync"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Work that ton618 bills waits when a workspace has no credits left, or a spending cap is reached (TON-621). It is stored
// in its thread's queue like a message during a hold (turn_hold.go), and starts after a top-up, a higher cap or the next month.
// A turn on a person's own agent, key and computer never waits.

// PausedWork is a turn that is about to start.
type PausedWork struct {
	WorkspaceID       string
	UserID            string // whom its model calls count for
	SandboxOwner      string // whom its sandbox counts for
	Cloud             bool
	RouteID, ModelKey string
}

// WorkPause says why a turn may not start now, or nil. onCredits: credits stand behind it, so it may finish below zero.
type WorkPause func(ctx context.Context, w PausedWork) (pause *protocol.WorkPause, onCredits bool, err error)

// SetWorkPause wires billing. While it isn't set nothing waits.
func (c *Coordinator) SetWorkPause(fn WorkPause) {
	c.cfgMu.Lock()
	c.workPauseFn = fn
	c.cfgMu.Unlock()
}

// PausedError is why a turn did not start. It is db.ErrTurnsHeld, so whatever knows a hold keeps the message.
type PausedError struct{ Pause protocol.WorkPause }

func (e *PausedError) Error() string        { return e.Pause.Message }
func (e *PausedError) Is(target error) bool { return target == db.ErrTurnsHeld }

// isPaused reports the pause that stopped a start.
func isPaused(err error) bool {
	var p *PausedError
	return errors.As(err, &p)
}

func (c *Coordinator) workPause(ctx context.Context, thread protocol.Thread, cloud bool, userID string) (*protocol.WorkPause, bool, error) {
	c.cfgMu.RLock()
	fn := c.workPauseFn
	c.cfgMu.RUnlock()
	if fn == nil {
		return nil, false, nil
	}
	return fn(ctx, PausedWork{WorkspaceID: thread.WorkspaceID, UserID: userID, SandboxOwner: firstNonEmptyStr(thread.CreatedByUserID, userID),
		Cloud: cloud, RouteID: thread.RouteID, ModelKey: thread.ModelKey})
}

// PausedStore is the optional Store extension (satisfied by *db.DB) that keeps the order of a paused queue.
type PausedStore interface {
	HoldQueuedMessages(ctx context.Context, threadID string) error
}

// pausedSeen is the last reason that a thread's viewers were told.
var pausedSeen sync.Map // threadID -> code

// keepPaused is for a queue whose first message may not start. All of it waits now, so nothing newer goes first.
func (c *Coordinator) keepPaused(ctx context.Context, thread protocol.Thread, err error) drainOutcome {
	if ps, ok := c.store.(PausedStore); ok {
		if err := ps.HoldQueuedMessages(ctx, thread.ID); err != nil {
			return drainFailed
		}
	}
	var p *PausedError
	errors.As(err, &p)
	if was, _ := pausedSeen.Swap(thread.ID, p.Pause.Code); was != p.Pause.Code {
		c.broadcastQueue(ctx, thread)
	}
	return drainPaused
}

// LookAtPausedAgain is for a top-up or a change of a plan or a cap: what waits tries again at once.
func (c *Coordinator) LookAtPausedAgain() { c.pausedAgain.Store(true) }

// showPause says of a queue that no operator holds why its first message waits.
func (c *Coordinator) showPause(ctx context.Context, threadID string, list []protocol.QueuedMessage) {
	first := slices.IndexFunc(list, func(q protocol.QueuedMessage) bool { return q.StartError == "" && q.AfterCut == "" })
	if first < 0 || !list[first].Held || c.IsTurnActive(threadID) {
		return
	}
	thread, err := c.store.GetThread(ctx, threadID)
	if err != nil {
		return
	}
	in := queuedRunInput(list[first : first+1])
	thread.ModelKey, thread.RouteID = firstNonEmptyStr(in.ModelKey, thread.ModelKey), firstNonEmptyStr(in.RouteID, thread.RouteID)
	tgt, err := c.store.GetTarget(ctx, thread.TargetID)
	if err != nil {
		return
	}
	pause, _, err := c.workPause(ctx, thread, isCloudTarget(tgt), TurnActingUser(thread, in.UserID))
	if err != nil || pause == nil {
		return
	}
	for i := first; i < len(list); i++ {
		if list[i].StartError == "" && list[i].AfterCut == "" {
			list[i].Paused = pause
		}
	}
}
