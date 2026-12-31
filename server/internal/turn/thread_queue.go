package turn

import (
	"context"
	"errors"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A thread's queue holds messages that become turns later: what a running turn doesn't take
// (TON-228, TON-381), and everything sent while an operator holds new turns (TON-386).

// WorkstreamQueueStore is the optional Store extension (satisfied by *db.DB) behind the queue.
type WorkstreamQueueStore interface {
	EnqueueThreadMessage(ctx context.Context, q protocol.QueuedMessage, workspaceID string) (protocol.QueuedMessage, error)
	ListThreadQueuedMessages(ctx context.Context, threadID string) ([]protocol.QueuedMessage, error)
	DeleteThreadQueuedMessage(ctx context.Context, threadID, id, senderUserID string) (bool, error)
	// NextQueuedRun reads the messages of the next turn; Store.StartThreadTurn takes them.
	NextQueuedRun(ctx context.Context, threadID string) ([]protocol.QueuedMessage, error)
	DropQueuedMessages(ctx context.Context, threadID string, ids []string, reason string) error
	SetQueuedStartError(ctx context.Context, threadID string, ids []string, reason string) error
	ThreadsWithQueuedMessages(ctx context.Context) ([]string, error)
}

// queueLocks lets one sender or drain at a time decide where a thread's next message goes, in the
// order in which they came.
var queueLocks sync.Map // threadID -> chan struct{} with room for the one that holds it

// lockThreadQueue waits for the thread's lock for as long as ctx allows.
func lockThreadQueue(ctx context.Context, threadID string) (unlock func(), err error) {
	v, _ := queueLocks.LoadOrStore(threadID, make(chan struct{}, 1))
	lock := v.(chan struct{})
	select {
	case lock <- struct{}{}:
		return func() { <-lock }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// enqueue stores a message that waits for the thread. why is the error of the start that it had, if any.
func (c *Coordinator) enqueue(ctx context.Context, qs WorkstreamQueueStore, thread protocol.Thread, input StartTurnInput, why error) (SendResult, error) {
	if strings.TrimSpace(input.Message) == "" && len(input.Attachments) == 0 {
		return SendResult{}, ErrMessageRequired
	}
	held, err := c.mustWait(ctx, thread.ID)
	if err != nil {
		return SendResult{}, err
	}
	held = held || isPaused(why)
	input = input.withoutTokens()
	input.Attachments = c.withTypedMentions(ctx, thread, input.UserID, input.Message, input.Attachments)
	if input.PlanMode == nil && !thread.PlanMode { // it says nothing, and a plan that waits before it must not make it one
		input.PlanMode = new(bool)
	}
	msg := protocol.QueuedMessage{
		ThreadID:       thread.ID,
		SenderUserID:   strings.TrimSpace(input.UserID),
		CausedBy:       strings.TrimSpace(input.CausedBy),
		CausedVia:      input.CausedVia,
		CausedDirectly: input.CausedDirectly,
		Message:        input.Message,
		Attachments:    input.Attachments,
		Source:         input.Source,
		Intent:         input.Intent,
		ReplyTo:        cloneTurnReplyRef(input.ReplyTo),
		Held:           held,
		PlanMode:       isPlanInput(input),
	}
	if input.replaces != nil {
		msg.Replaces = input.replaces.ID
	}
	if held || !protocol.IsWorkstream(thread) || !c.IsTurnActive(thread.ID) {
		msg.Options = queuedOptions(input)
	} else { // behind another member's turn it runs with the workstream's settings, but a plan stays a plan
		msg.Options = &protocol.QueuedTurnOptions{PlanMode: input.PlanMode, AutoWake: input.AutoWake, CountsAsWake: input.CountsAsWake}
	}
	q, err := qs.EnqueueThreadMessage(ctx, msg, thread.WorkspaceID)
	if err != nil {
		return SendResult{}, err
	}
	c.broadcastQueue(ctx, thread)
	// The running turn may have ended between the check and the insert: drain now. What a hold left
	// behind starts a few threads at a time, through the sweeper.
	if !held && !c.IsTurnActive(thread.ID) {
		go c.DrainThreadQueue(context.WithoutCancel(ctx), thread.ID)
	}
	q.Held = held && c.TurnsHeld(ctx) // else it only waits for the messages before it
	var paused *PausedError
	if errors.As(why, &paused) && !q.Held {
		q.Paused = &paused.Pause
	}
	return SendResult{Queued: &q}, nil
}

// drainOutcome is what DrainThreadQueue did.
type drainOutcome int

const (
	drainIdle    drainOutcome = iota // nothing to start now
	drainStarted                     // a turn started
	drainFailed                      // a start failed and is worth another try later
	drainPaused                      // no credits, or a cap (work_pause.go)
)

// DrainThreadQueue starts the next queued run of an idle thread as a turn acting as its sender. It does
// nothing while a turn runs (that turn's end drains again), while turns are held, or when the queue
// is empty. A run leaves the queue in the transaction that creates its turn. One that can never
// start doesn't block the rest: see settleUnsent.
func (c *Coordinator) DrainThreadQueue(ctx context.Context, threadID string) {
	c.drainThreadQueue(ctx, threadID)
}

func (c *Coordinator) drainThreadQueue(ctx context.Context, threadID string) drainOutcome {
	qs, ok := c.queueStore()
	if !ok {
		return drainIdle
	}
	if c.IsTurnActive(threadID) {
		return drainIdle // without waiting for a sender who waits for that turn
	}
	unlock, err := lockThreadQueue(ctx, threadID)
	if err != nil {
		return drainIdle
	}
	defer unlock()
	if c.peerOwnsTurn(threadID) || c.crewWakeForwardSet() {
		return drainIdle // active turn on peer, or draining (hot-reload) generation leaves the queue to the active one
	}
	if c.IsTurnActive(threadID) || c.TurnsHeld(ctx) {
		return drainIdle
	}
	if waiting, err := waitingMessages(ctx, qs, threadID); err != nil || len(waiting) == 0 {
		return drainIdle
	}
	// Reserve c.active[threadID] BEFORE reading the run from DB so no direct StartTurn caller can jump
	// ahead of the drained run (TON-306).
	slot := &managedTurn{
		threadID:  threadID,
		cancelCtx: func() {},
		startedAt: time.Now(),
		done:      make(chan struct{}),
	}
	c.mu.Lock()
	if c.isRetiringLocked(threadID, "") || c.active[threadID] != nil {
		c.mu.Unlock()
		return drainIdle
	}
	c.active[threadID] = slot
	c.mu.Unlock()
	defer c.releaseSlot(slot)

	for range db.MaxHeldMessagesPerThread {
		thread, err := c.store.GetThread(ctx, threadID)
		if err != nil || thread.Archived {
			return drainIdle
		}
		run, err := qs.NextQueuedRun(ctx, threadID)
		if err != nil || len(run) == 0 {
			return drainIdle
		}
		if run[0].Held && c.cloudNotReady(ctx, thread) {
			return drainIdle // kept until Cloud is on again
		}
		input, ids := queuedRunInput(run), queuedIDs(run)
		if aside, err := c.putAsideForOwner(ctx, thread, run, &input); err != nil {
			return drainIdle
		} else if aside {
			c.broadcastQueue(ctx, thread)
			continue
		}
		if protocol.IsWorkstream(thread) && !protocol.IsWorkstreamMember(thread, input.UserID) && strings.TrimSpace(input.UserID) != "" {
			// A message from someone who is no longer a member never runs (captain decision).
			if input.Source != nil {
				c.notifyMessagesDropped(thread, []*protocol.MessageSource{input.Source}, false, "")
			}
			if err := qs.DropQueuedMessages(ctx, threadID, ids, "Its sender left the workstream"); err != nil {
				return drainIdle
			}
			c.broadcastQueue(ctx, thread)
			continue
		}
		if err = c.checkQueuedSender(ctx, thread, input); err == nil {
			_, err = c.startTurn(ctx, threadID, input, slot, ids)
		}
		switch {
		case err == nil:
			queuedRetries.Delete(ids[0])
			pausedSeen.Delete(threadID)
			if input.CountsAsWake {
				c.crewWaker.count(threadID)
			}
			c.broadcastQueue(ctx, thread)
			return drainStarted
		case isPaused(err):
			return c.keepPaused(ctx, thread, err)
		case errors.Is(err, db.ErrTurnsHeld), errors.Is(err, ErrTurnAlreadyActive), errors.Is(err, db.ErrThreadBusy):
			return drainIdle // still queued; ErrThreadBusy: another server runs a turn of this thread
		case errors.Is(err, db.ErrQueuedMessageGone):
			continue // withdrawn, or another server started it
		case errors.Is(err, ErrNeedsPerson) && (canWaitUnread(input) || isCaptainDispatch(input.Source)): // it was accepted
			if err := c.putAside(ctx, thread, run, UnconfirmedNote); err != nil {
				return drainIdle
			}
			queuedRetries.Delete(ids[0])
			c.broadcastQueue(ctx, thread)
		case errors.Is(err, ErrComputerOffline) && (run[0].Source == nil || run[0].Source.Kind == protocol.MessageSourceThread):
			return drainFailed // what a person or another thread wrote waits for the computer, however long that takes (TON-543)
		case queuedRunUnsendable(err):
			// It can never start as sent (an invalid attachment, a sender who left, a device rule).
			if !c.settleUnsent(ctx, qs, thread, run, err) {
				return drainIdle
			}
		default:
			// Something that may pass (database, cloud, route lookup): it is still at the head, the
			// running turn's end or the sweeper tries again.
			n := noteQueuedRetry(ids[0])
			if n <= maxQueuedRunRetries {
				log.Printf("thread %s: queued message kept for a retry: %s", threadID, errkind.Of(err))
				return drainFailed
			}
			if !c.settleUnsent(ctx, qs, thread, run, err) {
				return drainIdle
			}
		}
	}
	return drainIdle
}

// settleUnsent takes a run that doesn't start out of the way of the rest. A person's message stays
// visible with the reason, so they can copy it (in a workstream only one from a hold); everything
// else is dropped.
func (c *Coordinator) settleUnsent(ctx context.Context, qs WorkstreamQueueStore, thread protocol.Thread, run []protocol.QueuedMessage, why error) bool {
	head, ids := run[0], queuedIDs(run)
	queuedRetries.Delete(ids[0])
	var err error
	if ns, ok := c.store.(NoteStore); ok && head.Source != nil {
		// What waited for a captain is not lost with a turn that can't start: the next one reads it (TON-471).
		if ids, err = ns.NoteAgain(ctx, thread.ID, ids); err == nil && len(ids) == 0 {
			log.Printf("thread %s: its waiting messages stay for its next turn: %s", thread.ID, errkind.Of(why))
			c.broadcastQueue(ctx, thread)
			c.showWaiting(ctx, thread, head.SenderUserID)
			return true
		}
		if err != nil {
			return false
		}
	}
	if isCaptainDispatch(head.Source) { // its captain was told that it is accepted, so it is kept (TON-638)
		if err := c.putAside(ctx, thread, run, NotStartedNote); err != nil {
			return false
		}
		log.Printf("thread %s: a dispatch did not start and waits as a note: %s", thread.ID, errkind.Of(why))
		c.broadcastQueue(ctx, thread)
		return true
	}
	if (head.Held || !protocol.IsWorkstream(thread)) && (head.Source == nil || head.Source.Kind == protocol.MessageSourceConnector) {
		err = qs.SetQueuedStartError(ctx, thread.ID, ids, why.Error())
	} else {
		err = qs.DropQueuedMessages(ctx, thread.ID, ids, why.Error())
	}
	if err != nil {
		log.Printf("thread %s: queued message from %s: %s", thread.ID, head.SenderUserID, errkind.Of(err))
		return false
	}
	log.Printf("thread %s: queued message from %s did not start: %s", thread.ID, head.SenderUserID, errkind.Of(why))
	if src := queuedRunInput(run).Source; src != nil {
		c.notifyMessagesDropped(thread, []*protocol.MessageSource{src}, true, why.Error())
	}
	c.broadcastQueue(ctx, thread)
	return true
}

func queuedIDs(run []protocol.QueuedMessage) []string {
	ids := make([]string, len(run))
	for i, q := range run {
		ids[i] = q.ID
	}
	return ids
}

// queuedRunInput merges a queued run (one sender's consecutive messages) into one turn input.
func queuedRunInput(run []protocol.QueuedMessage) StartTurnInput {
	head := run[0]
	var src *protocol.MessageSource
	if head.Source != nil {
		cp := *head.Source
		if cp.Kind == protocol.MessageSourceConnector && len(run) > 1 {
			var ids []string
			seen := make(map[string]bool, len(run))
			for _, q := range run {
				if q.Source == nil {
					continue
				}
				if mid := strings.TrimSpace(q.Source.ExternalMessageID); mid != "" && !seen[mid] {
					seen[mid] = true
					ids = append(ids, mid)
				}
			}
			if len(ids) > 0 {
				cp.ExternalMessageID = ids[len(ids)-1]
				if len(ids) > 1 {
					cp.MergedMessageIDs = ids[:len(ids)-1]
				}
			}
		}
		cp.Report = queuedReport(run)
		src = &cp
	}
	in := StartTurnInput{UserID: head.SenderUserID, Source: src, Intent: head.Intent, ReplyTo: cloneTurnReplyRef(head.ReplyTo)}
	if o := head.Options; o != nil {
		in.Harness, in.ModelKey, in.RouteID, in.Effort = o.Harness, o.ModelKey, o.RouteID, o.Effort
		in.FastMode, in.PlanMode, in.PromptPrefix, in.AutoWake, in.CountsAsWake = o.FastMode, o.PlanMode, o.PromptPrefix, o.AutoWake, o.CountsAsWake
	}
	parts, cause := make([]string, 0, len(run)), head.Cause()
	for _, q := range run {
		cause = cause.With(q.Cause())
		if t := strings.TrimSpace(q.Message); t != "" {
			parts = append(parts, q.Message)
		}
		in.Attachments = append(in.Attachments, q.Attachments...)
		in.CountsAsWake = in.CountsAsWake || (q.Options != nil && q.Options.CountsAsWake)
	}
	in.Message = strings.Join(parts, "\n\n")
	return in.CausedAs(cause)
}

func queuedOptions(in StartTurnInput) *protocol.QueuedTurnOptions {
	return &protocol.QueuedTurnOptions{Harness: in.Harness, ModelKey: in.ModelKey, RouteID: in.RouteID, Effort: in.Effort,
		FastMode: in.FastMode, PlanMode: in.PlanMode, PromptPrefix: in.PromptPrefix, AutoWake: in.AutoWake, CountsAsWake: in.CountsAsWake}
}

// queuedRunUnsendable reports whether a queued run can never start as sent, so retrying it would
// only wedge the queue: invalid input, the workstream membership rules, a device the thread may
// not use. Typed errors only: a transient failure that mentions an attachment stays retryable.
func queuedRunUnsendable(err error) bool {
	switch {
	case errors.Is(err, ErrMessageRequired), errors.Is(err, ErrInvalidInput), errors.Is(err, ErrSenderLostAccess), errors.Is(err, ErrNeedsPerson),
		errors.Is(err, ErrWorkstreamNotMember), errors.Is(err, ErrWorkstreamNoSender),
		errors.Is(err, ErrWorkstreamCloudOnly), errors.Is(err, ErrSenderNotDeviceOwner),
		errors.Is(err, ErrSideThreadHarnessLocked), errors.Is(err, ErrParentThreadUnavailable):
		return true
	}
	return false
}

// maxQueuedRunRetries bounds how often one queued run is tried again after a start error that
// looked transient; past it the run is settled, so a permanent failure (Cloud turned off, the
// target removed) never wedges everyone behind it.
const maxQueuedRunRetries = 5

// queuedRetries counts start failures per queued message (head of a run), in memory: a restart
// gives a run a fresh allowance, which is fine (the sweeper is slow).
var queuedRetries sync.Map // queued message id -> *atomic.Int32

func noteQueuedRetry(id string) int32 {
	v, _ := queuedRetries.LoadOrStore(id, new(atomic.Int32))
	return v.(*atomic.Int32).Add(1)
}
