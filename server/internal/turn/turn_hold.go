package turn

import (
	"context"
	"errors"
	"fmt"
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

// After a hold the waiting threads start a few at a time, over all servers together.
const (
	queueSweepEvery   = 2 * time.Second
	queueSweepGap     = 1900 * time.Millisecond // a little less, so one server never skips its own round
	queueSweepStarts  = 2
	queueRetryAfter   = 30 * time.Second
	queueSweepStartup = 5 * time.Second
	leftUpdatesEvery  = 30 * time.Second
)

// TurnHoldStore is the optional Store extension (satisfied by *db.DB) behind the hold.
type TurnHoldStore interface {
	GetTurnHold(ctx context.Context) (db.TurnHold, error)
	TurnHoldStatus(ctx context.Context) (db.TurnHoldStatus, error)
	StartTurnHold(ctx context.Context, by string, minutes int) (db.TurnHoldStatus, error)
	ChangeTurnHoldEnd(ctx context.Context, by string, minutes int) (db.TurnHoldStatus, error)
	EndTurnHold(ctx context.Context, by string) (db.TurnHoldStatus, error)
	ExpireTurnHold(ctx context.Context) (db.TurnHoldStatus, error)
	TakeTurnHoldChanges(ctx context.Context) ([]db.TurnHoldChange, error)
	ThreadMustWait(ctx context.Context, threadID string) (bool, error)
	ClaimQueueSweep(ctx context.Context, every time.Duration) (bool, error)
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

func (c *Coordinator) TurnHoldStatus(ctx context.Context) (db.TurnHoldStatus, error) {
	return c.withHold(func(hs TurnHoldStore) (db.TurnHoldStatus, error) { return hs.TurnHoldStatus(ctx) })
}

// HoldTurns holds new turns (minutes 0 = the default). A hold that is on stays as it is.
func (c *Coordinator) HoldTurns(ctx context.Context, by string, minutes int) (db.TurnHoldStatus, error) {
	defer c.noticeHold(ctx)
	return c.withHold(func(hs TurnHoldStore) (db.TurnHoldStatus, error) { return hs.StartTurnHold(ctx, by, minutes) })
}

// ChangeHoldEnd is HoldTurns that also moves the end of a hold that is on.
func (c *Coordinator) ChangeHoldEnd(ctx context.Context, by string, minutes int) (db.TurnHoldStatus, error) {
	defer c.noticeHold(ctx)
	return c.withHold(func(hs TurnHoldStore) (db.TurnHoldStatus, error) { return hs.ChangeTurnHoldEnd(ctx, by, minutes) })
}

// ResumeTurns ends the hold. The waiting messages start through the queue sweeper.
func (c *Coordinator) ResumeTurns(ctx context.Context, by string) (db.TurnHoldStatus, error) {
	defer c.noticeHold(ctx)
	return c.withHold(func(hs TurnHoldStore) (db.TurnHoldStatus, error) { return hs.EndTurnHold(ctx, by) })
}

func (c *Coordinator) withHold(fn func(TurnHoldStore) (db.TurnHoldStatus, error)) (db.TurnHoldStatus, error) {
	hs, ok := c.holdStore()
	if !ok {
		return db.TurnHoldStatus{}, ErrHoldUnavailable
	}
	st, err := fn(hs)
	st.UnsavedUpdates = c.unsavedUpdates()
	return st, err
}

// SetOnTurnHoldChanged wires the audit log for changes of the hold, whoever made them.
func (c *Coordinator) SetOnTurnHoldChanged(fn func(db.TurnHoldChange)) {
	c.cfgMu.Lock()
	c.onHoldChanged = fn
	c.cfgMu.Unlock()
}

// noticeHold reports whether turns are held. It ends a hold at its time, logs what changed since the last
// look (one server does) and redraws the queues of this server's viewers. A change can come from
// anywhere: the operator, another server, a deploy script in the database.
func (c *Coordinator) noticeHold(ctx context.Context) (held bool) {
	hs, ok := c.holdStore()
	if !ok {
		return false
	}
	h, err := hs.GetTurnHold(ctx)
	if err != nil {
		return true
	}
	if !h.Active && h.HeldUntil != nil && h.EndedAt == nil {
		st, err := hs.ExpireTurnHold(ctx)
		if err != nil {
			return true
		}
		h = st.TurnHold
	}
	c.mu.Lock()
	changed := !sameHold(c.holdSeen, h)
	c.holdSeen = h
	c.mu.Unlock()
	if !changed {
		return h.Active
	}
	changes, err := hs.TakeTurnHoldChanges(ctx)
	if err != nil {
		log.Printf("turns: %v", err)
	}
	c.cfgMu.RLock()
	report := c.onHoldChanged
	c.cfgMu.RUnlock()
	for _, ch := range changes {
		log.Printf("turns: %s", describeHoldChange(ch))
		if report != nil {
			report(ch)
		}
	}
	c.broadcastWaitingQueues(ctx)
	return h.Active
}

func sameHold(a, b db.TurnHold) bool {
	same := func(x, y *time.Time) bool { return (x == nil) == (y == nil) && (x == nil || x.Equal(*y)) }
	return a.Active == b.Active && same(a.StartedAt, b.StartedAt) && same(a.HeldUntil, b.HeldUntil) && same(a.EndedAt, b.EndedAt)
}

func describeHoldChange(ch db.TurnHoldChange) string {
	until, why := "", ""
	if ch.HeldUntil != nil {
		until = ch.HeldUntil.UTC().Format(time.RFC3339)
	}
	if ch.Reason != "" {
		why = ": " + ch.Reason
	}
	switch ch.Action {
	case "hold":
		return fmt.Sprintf("%s holds new turns until %s%s (%d still run)", ch.By, until, why, ch.RunningTurns)
	case "change_end":
		return fmt.Sprintf("%s changed the end of the hold to %s%s", ch.By, until, why)
	case "resume":
		return ch.By + " ended the hold, waiting messages start now"
	}
	return "the hold ended by itself at " + until + ", waiting messages start now"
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
// not followed by every waiting turn at once. It also ends a hold at its time, delivers crew
// updates that were left behind and stores ends of turns that could not be stored.
func (c *Coordinator) RunQueueSweeper(ctx context.Context) {
	retryAt := map[string]time.Time{}
	timer := time.NewTimer(queueSweepStartup)
	defer timer.Stop()
	var leftAt time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			c.retryTurnEnds(ctx)
			if time.Since(leftAt) >= leftUpdatesEvery && !c.crewWakeForwardSet() {
				leftAt = time.Now()
				c.sendLeftCrewUpdates(ctx)
			}
			c.sweepQueues(ctx, retryAt, queueSweepGap)
			timer.Reset(queueSweepEvery)
		}
	}
}

// sweepQueues starts at most queueSweepStarts turns, on one server per gap. retryAt: threads whose start
// failed wait.
func (c *Coordinator) sweepQueues(ctx context.Context, retryAt map[string]time.Time, gap time.Duration) {
	qs, ok := c.queueStore()
	if !ok || c.crewWakeForwardSet() {
		return
	}
	held := c.noticeHold(ctx)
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
	if hs, ok := c.holdStore(); ok {
		if mine, err := hs.ClaimQueueSweep(ctx, gap); err != nil || !mine {
			return
		}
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
