package turn

import (
	"context"
	"errors"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// How a crew turn ended is stored before the turn counts as ended, and stays stored until the thread it is
// for has it. So "no turn is running" also means that no crew update can be lost (TON-386).

// CrewUpdateStore is the optional Store extension (satisfied by *db.DB) that keeps crew updates.
type CrewUpdateStore interface {
	PutCrewUpdate(ctx context.Context, u db.CrewUpdate) (seq int64, err error)
	CrewUpdatesLeft(ctx context.Context, ids []string) ([]string, error)
	DropCrewUpdates(ctx context.Context, ids []string) error
	TakeLeftCrewUpdates(ctx context.Context, age, giveUp time.Duration) ([]db.CrewUpdate, error)
}

const (
	// A delivery takes at most the debounce, a look at the git stack and crewDeliveryTimeout.
	crewDeliveryTimeout = 30 * time.Second
	leftCrewUpdateAge   = time.Minute
	leftCrewUpdateEnd   = 24 * time.Hour
)

// maybeNotifyCaptainCrewEvent tells a crew thread's captain about something in a turn that still runs. How
// the turn ends goes through writeTurnEnd and sendCrewUpdate.
func (c *Coordinator) maybeNotifyCaptainCrewEvent(ctx context.Context, thread protocol.Thread, status, summary string) {
	if wakeID, err := c.crewWakeTarget(ctx, thread); err == nil && wakeID != "" {
		c.enqueueCrewWake(ctx, thread, wakeID, crewWakeEvent{fromTurn: true, Status: status, Summary: lastLineSummary(summary, 180)})
	}
}

// crewWakeTarget is the thread that hears about a crew thread, "" when none wants to. An error means that
// it can't be told now.
func (c *Coordinator) crewWakeTarget(ctx context.Context, thread protocol.Thread) (string, error) {
	botID := strings.TrimSpace(thread.CaptainID)
	if thread.IsCaptain || botID == "" {
		return "", nil
	}
	bot, err := c.store.GetThread(ctx, botID)
	if err != nil || !shouldAutoWakeBot(bot) {
		return "", ignoreNotFound(err)
	}
	// Crew started by an integration thread (TON-75) report back to that thread, so the work
	// for a Lark conversation never lands in the captain's main chat.
	if origin := strings.TrimSpace(thread.OriginThreadID); origin != "" {
		o, err := c.store.GetThread(ctx, origin)
		if err == nil && !o.Archived && o.IntegrationBotID == bot.ID {
			return o.ID, nil
		}
		if ignoreNotFound(err) != nil {
			return "", err
		}
	}
	return bot.ID, nil
}

func ignoreNotFound(err error) error {
	if errors.Is(err, db.ErrNotFound) {
		return nil
	}
	return err
}

// enqueueCrewWake fills in what ev says about thread and passes it to the coalescer.
func (c *Coordinator) enqueueCrewWake(ctx context.Context, thread protocol.Thread, wakeID string, ev crewWakeEvent) {
	ev.ThreadID, ev.Code, ev.Title, ev.Branch = thread.ID, thread.Code, thread.Title, thread.Branch
	if iss, ok := c.crewAssignedIssue(ctx, thread); ok {
		ev.IssueCode = strings.TrimSpace(iss.Code)
		ev.IssueStatus = string(iss.Status)
	}
	ev.StackParent, ev.StackBehind, ev.RestackChildren = c.crewStackState(ctx, thread)
	c.crewWaker.Enqueue(wakeID, ev)
}

// newestCrewEvent merges two events about one crew thread: the newest status, and the newest stored update,
// whose delivery settles the older ones too.
func newestCrewEvent(old, ev crewWakeEvent) crewWakeEvent {
	newest, other := ev, old
	switch {
	case ev.fromTurn:
	case old.fromTurn:
		if ev.left {
			newest, other = old, ev
		}
	case ev.UpdateSeq < old.UpdateSeq:
		newest, other = old, ev
	}
	if other.UpdateSeq > newest.UpdateSeq {
		newest.UpdateID, newest.UpdateSeq = other.UpdateID, other.UpdateSeq
	}
	return newest
}

// storeCrewUpdate stores how a crew turn ended. It returns nil when nobody wants to hear about it.
func (c *Coordinator) storeCrewUpdate(ctx context.Context, threadID, status, summary string) (*db.CrewUpdate, error) {
	thread, err := c.store.GetThread(ctx, threadID)
	if err != nil {
		return nil, ignoreNotFound(err)
	}
	botID, err := c.crewWakeTarget(ctx, thread)
	if err != nil || botID == "" {
		return nil, err
	}
	u := &db.CrewUpdate{BotID: botID, ThreadID: thread.ID, Status: status, Summary: lastLineSummary(summary, 180)}
	if us, ok := c.store.(CrewUpdateStore); ok {
		u.ID = uuid.NewString()
		if u.Seq, err = us.PutCrewUpdate(ctx, *u); err != nil {
			return nil, err
		}
	}
	return u, nil
}

// sendCrewUpdate passes a stored update on to its captain. left: it waited in the store.
func (c *Coordinator) sendCrewUpdate(ctx context.Context, u db.CrewUpdate, left bool) {
	thread, err := c.store.GetThread(ctx, u.ThreadID)
	if errors.Is(err, db.ErrNotFound) {
		c.dropCrewUpdates([]string{u.ID})
	}
	if err == nil {
		c.enqueueCrewWake(ctx, thread, u.BotID, crewWakeEvent{UpdateID: u.ID, UpdateSeq: u.Seq, left: left, Status: u.Status, Summary: u.Summary})
	}
}

// sendLeftCrewUpdates delivers what a stopped server left behind, and what could not be delivered.
func (c *Coordinator) sendLeftCrewUpdates(ctx context.Context) {
	us, ok := c.store.(CrewUpdateStore)
	if !ok {
		return
	}
	left, err := us.TakeLeftCrewUpdates(ctx, leftCrewUpdateAge, leftCrewUpdateEnd)
	if err != nil {
		log.Printf("turns: %v", err)
	}
	for _, u := range left {
		c.sendCrewUpdate(ctx, u, true)
	}
}

func (c *Coordinator) dropCrewUpdates(ids []string) {
	us, ok := c.store.(CrewUpdateStore)
	if !ok || len(ids) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := us.DropCrewUpdates(ctx, ids); err != nil {
		log.Printf("turns: %v", err)
	}
}

// deliverCrewWakeLocal wakes a captain (or an integration thread) with crew updates on this server. A
// new turn or a queued message takes the stored updates along in its transaction. When it fails for
// now, they stay stored and sendLeftCrewUpdates tries again.
func (c *Coordinator) deliverCrewWakeLocal(botID, message string, source *protocol.MessageSource) {
	ctx, cancel := context.WithTimeout(context.Background(), crewDeliveryTimeout)
	defer cancel()

	wants, err := c.wantsCrewWake(ctx, botID)
	if err != nil {
		return
	}
	if !wants {
		c.dropCrewUpdates(storedUpdateIDs(source))
		return
	}
	var res SendResult
	var sendErr error
	for range 3 { // again without the updates that another server delivered meanwhile
		left, err := c.withoutDelivered(ctx, source)
		if err != nil {
			log.Printf("thread %s: crew update not delivered yet: %v", botID, err)
			return
		}
		if left != source {
			if len(left.Items) == 0 {
				c.crewWaker.refund(botID)
				return
			}
			source, message = left, formatCrewWakeMessage(crewWakeEvents(left))
		}
		if res, sendErr = c.SendOrSteer(ctx, botID, StartTurnInput{
			Message:  message,
			AutoWake: true,
			Source:   source,
		}); !errors.Is(sendErr, db.ErrCrewUpdateGone) {
			break
		}
	}
	switch {
	case sendErr != nil:
		c.crewWaker.refund(botID)
		if queuedRunUnsendable(sendErr) {
			c.dropCrewUpdates(storedUpdateIDs(source))
		} else {
			log.Printf("thread %s: crew update not delivered yet: %v", botID, sendErr)
		}
	case res.Steer != nil:
		c.dropCrewUpdates(storedUpdateIDs(source)) // the running turn has them
	case res.Queued != nil:
		c.crewWaker.refund(botID) // it did not wake the bot yet
	}
}

// wantsCrewWake: the thread is a captain that wakes on crew updates, or an integration thread of one.
func (c *Coordinator) wantsCrewWake(ctx context.Context, botID string) (bool, error) {
	bot, err := c.store.GetThread(ctx, botID)
	if err == nil && bot.IntegrationBotID != "" && !bot.IsCaptain {
		if bot.Archived {
			return false, nil
		}
		bot, err = c.store.GetThread(ctx, bot.IntegrationBotID)
	}
	if errors.Is(err, db.ErrNotFound) {
		return false, nil
	}
	return err == nil && shouldAutoWakeBot(bot), err
}

// withoutDelivered leaves out the stored updates that are gone. It returns source itself when none is.
func (c *Coordinator) withoutDelivered(ctx context.Context, source *protocol.MessageSource) (*protocol.MessageSource, error) {
	us, ok := c.store.(CrewUpdateStore)
	ids := storedUpdateIDs(source)
	if !ok || len(ids) == 0 {
		return source, nil
	}
	left, err := us.CrewUpdatesLeft(ctx, ids)
	if err != nil || len(left) == len(ids) {
		return source, err
	}
	out := *source
	out.Items = slices.DeleteFunc(slices.Clone(source.Items), func(item protocol.MessageSourceItem) bool {
		return item.UpdateID != "" && !slices.Contains(left, item.UpdateID)
	})
	return &out, nil
}

// crewWakeEvents is the reverse of crewWakeSource.
func crewWakeEvents(source *protocol.MessageSource) (evs []crewWakeEvent) {
	for _, item := range source.Items {
		evs = append(evs, crewWakeEvent{UpdateID: item.UpdateID, ThreadID: item.ThreadID, Code: item.ThreadCode, Title: item.Title, Status: item.Status,
			IssueCode: item.IssueCode, IssueStatus: item.IssueStatus, Branch: item.Branch, Summary: item.Summary,
			StackParent: item.StackParent, StackBehind: item.StackBehind, RestackChildren: item.RestackChildren})
	}
	return evs
}

func storedUpdateIDs(source *protocol.MessageSource) (ids []string) {
	if source == nil {
		return nil
	}
	for _, item := range source.Items {
		if id := strings.TrimSpace(item.UpdateID); id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

// refund takes back one counted wake: the cap is about turns the bot ran without a person, and this
// one did not start a turn.
func (w *crewWakeCoalescer) refund(botID string) {
	if w == nil {
		return
	}
	w.mu.Lock()
	if w.consecutive[botID] > 0 {
		w.consecutive[botID]--
	}
	w.mu.Unlock()
}

// drop gives up on what the auto-wake cap holds back.
func (w *crewWakeCoalescer) drop(buckets ...*botWakeBucket) {
	var ids []string
	for _, b := range buckets {
		for _, ev := range b.events {
			if ev.UpdateID != "" {
				ids = append(ids, ev.UpdateID)
			}
		}
	}
	if len(ids) > 0 && w.dropped != nil {
		w.dropped(ids)
	}
}

func (w *crewWakeCoalescer) delivered() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.delivering--; w.delivering == 0 && w.idle != nil {
		close(w.idle)
		w.idle = nil
	}
}

// Wait returns when no delivery is under way, or when ctx ends.
func (w *crewWakeCoalescer) Wait(ctx context.Context) {
	if w == nil {
		return
	}
	w.mu.Lock()
	if w.delivering == 0 {
		w.mu.Unlock()
		return
	}
	if w.idle == nil {
		w.idle = make(chan struct{})
	}
	idle := w.idle
	w.mu.Unlock()
	select {
	case <-idle:
	case <-ctx.Done():
	}
}
