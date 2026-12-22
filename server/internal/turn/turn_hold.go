package turn

import (
	"context"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// An operator holds new turns while an update is installed (TON-386). Running turns finish and still
// take messages, answers and Stop. Whatever would start a turn is stored in its thread's queue and
// runs after the hold, in order. The database decides: every turn is created in a transaction
// that reads the hold (db.CreateTurn), so all servers on it agree.

// Limits of a hold: it always has an end, so it can't be forgotten.
const (
	DefaultTurnHold = 15 * time.Minute
	MaxTurnHold     = 60 * time.Minute
)

// After a hold the waiting threads start a few at a time.
const (
	queueSweepEvery   = 2 * time.Second
	queueSweepStarts  = 2
	queueRetryAfter   = 30 * time.Second
	queueSweepStartup = 5 * time.Second
)

// TurnHoldStore is the optional Store extension (satisfied by *db.DB) behind the hold.
type TurnHoldStore interface {
	GetTurnHold(ctx context.Context) (db.TurnHold, error)
	StartTurnHold(ctx context.Context, by string, length time.Duration) (db.TurnHold, error)
	EndTurnHold(ctx context.Context) (db.TurnHold, bool, error)
	ExpireTurnHold(ctx context.Context) (db.TurnHold, bool, error)
	CountTurnHold(ctx context.Context) (db.TurnHoldCounts, error)
	ThreadMustWait(ctx context.Context, threadID string) (bool, error)
}

// ErrHoldUnavailable: the store can't hold turns (tests, older stores).
var ErrHoldUnavailable = errors.New("this server can't hold new turns")

func (c *Coordinator) holdStore() (TurnHoldStore, bool) {
	hs, ok := c.store.(TurnHoldStore)
	return hs, ok
}

// TurnsHeld reports whether an operator holds new turns now. A failed read counts as held: the
// queue waits, and creating a turn reads the hold again anyway.
func (c *Coordinator) TurnsHeld(ctx context.Context) bool {
	hs, ok := c.holdStore()
	if !ok {
		return false
	}
	h, err := hs.GetTurnHold(ctx)
	return err != nil || h.Active
}

// mustWait: a new turn on the thread has to be stored, because turns are held or because messages
// from a hold still wait there and go first.
func (c *Coordinator) mustWait(ctx context.Context, threadID string) (bool, error) {
	hs, ok := c.holdStore()
	if !ok {
		return false, nil
	}
	return hs.ThreadMustWait(ctx, threadID)
}

// TurnHoldStatus is the hold with what it waits for and what waits for it.
type TurnHoldStatus struct {
	db.TurnHold
	db.TurnHoldCounts
}

func (c *Coordinator) TurnHoldStatus(ctx context.Context) (TurnHoldStatus, error) {
	hs, ok := c.holdStore()
	if !ok {
		return TurnHoldStatus{}, ErrHoldUnavailable
	}
	h, err := hs.GetTurnHold(ctx)
	if err != nil {
		return TurnHoldStatus{}, err
	}
	n, err := hs.CountTurnHold(ctx)
	return TurnHoldStatus{h, n}, err
}

// HoldTurns starts a hold, or changes the end of the one that is on.
func (c *Coordinator) HoldTurns(ctx context.Context, by string, length time.Duration) (TurnHoldStatus, error) {
	hs, ok := c.holdStore()
	if !ok {
		return TurnHoldStatus{}, ErrHoldUnavailable
	}
	h, err := hs.StartTurnHold(ctx, by, length)
	if err != nil {
		return TurnHoldStatus{}, err
	}
	log.Printf("turns: new turns are held until %s (by %s)", h.HeldUntil.UTC().Format(time.RFC3339), by)
	c.broadcastWaitingQueues(ctx)
	return c.TurnHoldStatus(ctx)
}

// ResumeTurns ends the hold. The waiting messages start through the queue sweeper.
func (c *Coordinator) ResumeTurns(ctx context.Context) (TurnHoldStatus, error) {
	hs, ok := c.holdStore()
	if !ok {
		return TurnHoldStatus{}, ErrHoldUnavailable
	}
	_, ended, err := hs.EndTurnHold(ctx)
	if err != nil {
		return TurnHoldStatus{}, err
	}
	st, err := c.TurnHoldStatus(ctx)
	if ended {
		log.Printf("turns: the hold was ended, %d messages in %d threads start now", st.WaitingMessages, st.WaitingThreads)
		c.broadcastWaitingQueues(ctx)
	}
	return st, err
}

// expireHold reports whether turns are held, and switches a hold off when its time is over. It says
// so once, on one server.
func (c *Coordinator) expireHold(ctx context.Context) (held bool) {
	hs, ok := c.holdStore()
	if !ok {
		return false
	}
	h, err := hs.GetTurnHold(ctx)
	if err != nil || h.Active || h.HeldUntil == nil || h.EndedAt != nil {
		return err != nil || h.Active
	}
	h, ended, err := hs.ExpireTurnHold(ctx)
	if err != nil || !ended {
		return err != nil
	}
	n, _ := hs.CountTurnHold(ctx)
	log.Printf("turns: the hold from %s ended by itself at its time, %d messages in %d threads start now",
		h.StartedAt.UTC().Format(time.RFC3339), n.WaitingMessages, n.WaitingThreads)
	c.broadcastWaitingQueues(ctx)
	return false
}

// broadcastWaitingQueues redraws every queue: what its messages wait for has changed.
func (c *Coordinator) broadcastWaitingQueues(ctx context.Context) {
	qs, ok := c.queueStore()
	if !ok {
		return
	}
	ids, err := qs.ThreadsWithQueuedMessages(ctx)
	if err != nil {
		return
	}
	for _, id := range ids {
		c.NotifyQueueChanged(ctx, id)
	}
}

// StartOrHold starts a turn, or stores its message when turns are held (SendResult.Queued).
func (c *Coordinator) StartOrHold(ctx context.Context, threadID string, input StartTurnInput) (SendResult, error) {
	rec, err := c.StartTurn(ctx, threadID, input)
	if err == nil {
		return SendResult{Turn: &rec}, nil
	}
	if !errors.Is(err, db.ErrTurnsHeld) {
		return SendResult{}, err
	}
	qs, ok := c.queueStore()
	if !ok {
		return SendResult{}, err
	}
	thread, err := c.store.GetThread(ctx, threadID)
	if err != nil {
		return SendResult{}, err
	}
	input.Attachments = c.withTypedMentions(ctx, thread, input.UserID, input.Message, input.Attachments)
	q, err := qs.EnqueueThreadMessage(ctx, protocol.QueuedMessage{
		ThreadID:     thread.ID,
		SenderUserID: strings.TrimSpace(input.UserID),
		Message:      input.Message,
		Attachments:  input.Attachments,
		Source:       input.Source,
		Intent:       input.Intent,
		ReplyTo:      cloneTurnReplyRef(input.ReplyTo),
		Held:         true,
		Options:      queuedOptions(input),
	}, thread.WorkspaceID)
	if err != nil {
		return SendResult{}, err
	}
	c.broadcastQueue(ctx, thread)
	q.Held = c.TurnsHeld(ctx) // else it only waits for the messages before it
	return SendResult{Queued: &q}, nil
}

// ErrSenderLostAccess: the sender of a stored message can no longer write in the thread.
var ErrSenderLostAccess = errors.New("its sender can no longer write in this thread")

// SetQueuedSenderCheck wires who may still write to a thread when their stored message is about to
// start: nil, ErrSenderLostAccess, or another error when that can't be told now.
func (c *Coordinator) SetQueuedSenderCheck(fn func(ctx context.Context, thread protocol.Thread, userID string) error) {
	c.cfgMu.Lock()
	c.queuedSenderCheck = fn
	c.cfgMu.Unlock()
}

// checkQueuedSender looks at a message a person sent in the app. Agents, chats, automations and timers
// were checked when they sent, and a person who leaves the workspace takes their messages along.
func (c *Coordinator) checkQueuedSender(ctx context.Context, thread protocol.Thread, input StartTurnInput) error {
	c.cfgMu.RLock()
	fn := c.queuedSenderCheck
	c.cfgMu.RUnlock()
	if fn == nil || input.Source != nil || strings.TrimSpace(input.UserID) == "" || protocol.IsWorkstream(thread) {
		return nil
	}
	return fn(ctx, thread, input.UserID)
}

// cloudNotReady: the thread runs in Cloud, and this server has Cloud off (after going back to an
// older version, for example).
func (c *Coordinator) cloudNotReady(ctx context.Context, thread protocol.Thread) bool {
	tgt, err := c.store.GetTarget(ctx, thread.TargetID)
	if err != nil || !isCloudTarget(tgt) {
		return false
	}
	svc, _ := c.cloudService()
	return svc == nil || !svc.Enabled()
}

// RunQueueSweeper starts what waits in the queues of idle threads: after a hold, and what is left
// from before a restart. The longest waiting thread goes first, a few at a time, so an update is
// not followed by every waiting turn at once. It also ends a hold at its time.
func (c *Coordinator) RunQueueSweeper(ctx context.Context) {
	retryAt := map[string]time.Time{}
	timer := time.NewTimer(queueSweepStartup)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			c.sweepQueues(ctx, retryAt)
			timer.Reset(queueSweepEvery)
		}
	}
}

// sweepQueues starts at most queueSweepStarts turns. retryAt: threads whose start failed wait.
func (c *Coordinator) sweepQueues(ctx context.Context, retryAt map[string]time.Time) {
	qs, ok := c.queueStore()
	if !ok || c.crewWakeForwardSet() {
		return
	}
	held := c.expireHold(ctx)
	ids, err := qs.ThreadsWithQueuedMessages(ctx)
	if err != nil {
		return
	}
	if len(ids) == 0 {
		clear(retryAt)
		return
	}
	if held {
		return
	}
	started := 0
	for _, id := range ids {
		if started == queueSweepStarts || ctx.Err() != nil {
			return
		}
		if time.Now().Before(retryAt[id]) {
			continue
		}
		delete(retryAt, id)
		switch c.drainThreadQueue(ctx, id) {
		case drainStarted:
			started++
		case drainFailed:
			retryAt[id] = time.Now().Add(queueRetryAfter)
		}
	}
}
