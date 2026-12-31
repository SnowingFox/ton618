package turn

import (
	"context"
	"errors"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/hiddentoken"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// How a crew turn ended is stored before the turn counts as ended, and stays stored until the thread it is
// for has it. So "no turn is running" also means that no crew update can be lost (TON-386).

// TurnEndStore is the optional Store extension (satisfied by *db.DB) that keeps crew updates.
type TurnEndStore interface {
	PutCrewUpdate(ctx context.Context, u db.CrewUpdate) (pending bool, err error)
	CrewUpdatesLeft(ctx context.Context, turnIDs []string) ([]string, error)
	SettleCrewUpdates(ctx context.Context, turnIDs []string) error
	TakeLeftCrewUpdates(ctx context.Context, age, giveUp time.Duration) ([]db.CrewUpdate, error)
	SetThreadStatusAfter(ctx context.Context, threadID, turnID string, status protocol.ThreadStatus) error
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
	index, turnID := 0, ""
	c.mu.RLock()
	if m := c.active[thread.ID]; m != nil {
		index, turnID = m.turnIndex, m.turnID
	}
	c.mu.RUnlock()
	if wakeID, err := c.crewWakeTarget(ctx, thread); err == nil && wakeID != "" {
		c.enqueueCrewWake(ctx, thread, wakeID, crewWakeEvent{TurnIndex: index, TurnID: turnID, Status: status, Summary: lastLineSummary(hiddentoken.Hide(summary), 180)})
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
	c.crewWaker.Enqueue(wakeID, c.aboutCrew(ctx, thread, ev))
}

func (c *Coordinator) aboutCrew(ctx context.Context, thread protocol.Thread, ev crewWakeEvent) crewWakeEvent {
	ev.ThreadID, ev.Code, ev.Title, ev.Branch = thread.ID, thread.Code, thread.Title, thread.Branch
	// A stored end names the turn in UpdateID; a question or approval in TurnID.
	captain, _ := c.store.GetThread(ctx, thread.CaptainID)
	viewer := db.WithIssueViewer(ctx, captain.CreatedByUserID, thread.CaptainID)
	if iss, ok := c.crewTurnIssue(viewer, thread.ID, firstNonEmptyString(ev.UpdateID, ev.TurnID)); ok {
		ev.IssueCode = strings.TrimSpace(iss.Code)
		ev.IssueStatus = string(iss.Status)
	}
	ev.StackParent, ev.StackBehind, ev.RestackChildren = c.crewStackState(ctx, thread)
	return ev
}

func updateEvent(u db.CrewUpdate) crewWakeEvent {
	return crewWakeEvent{UpdateID: u.TurnID, TurnIndex: u.TurnIndex, ended: true, Status: u.Status, Summary: u.Summary}
}

// replaces reports whether ev is newer than old, an event about the same crew thread. A later turn beats an
// earlier one, and how a turn ended beats everything on its way.
func (ev crewWakeEvent) replaces(old crewWakeEvent) bool {
	if ev.TurnIndex != old.TurnIndex {
		return ev.TurnIndex > old.TurnIndex
	}
	return !old.ended
}

// storeCrewUpdate stores how a crew turn ended. It returns nil when there is nothing to deliver: nobody
// wants to hear about it, or its captain has it already or a newer one.
func (c *Coordinator) storeCrewUpdate(ctx context.Context, e turnEnd) (*db.CrewUpdate, error) {
	thread, err := c.store.GetThread(ctx, e.threadID)
	if err != nil {
		return nil, ignoreNotFound(err)
	}
	botID, err := c.crewWakeTarget(ctx, thread)
	if err != nil || botID == "" {
		return nil, err
	}
	u := &db.CrewUpdate{TurnID: e.turnID, TurnIndex: e.turnIndex, BotID: botID, ThreadID: thread.ID, Status: e.tell, Summary: lastLineSummary(e.summary, 180)}
	if ts, ok := c.store.(TurnEndStore); ok {
		if pending, err := ts.PutCrewUpdate(ctx, *u); err != nil || !pending {
			return nil, err
		}
	}
	return u, nil
}

// sendCrewUpdate passes a stored update on to its captain.
func (c *Coordinator) sendCrewUpdate(ctx context.Context, u db.CrewUpdate) {
	thread, err := c.store.GetThread(ctx, u.ThreadID)
	if err != nil {
		return // it stays stored; with a deleted thread it is gone
	}
	c.enqueueCrewWake(ctx, thread, u.BotID, updateEvent(u))
}

// sendLeftCrewUpdates delivers what a stopped server left behind, and what could not be delivered.
func (c *Coordinator) sendLeftCrewUpdates(ctx context.Context) {
	ts, ok := c.store.(TurnEndStore)
	if !ok {
		return
	}
	left, err := ts.TakeLeftCrewUpdates(ctx, leftCrewUpdateAge, leftCrewUpdateEnd)
	if err != nil {
		log.Printf("turns: %s", errkind.Of(err))
	}
	for _, u := range left {
		c.sendCrewUpdate(ctx, u)
	}
}

func (c *Coordinator) settleCrewUpdates(ids []string) {
	ts, ok := c.store.(TurnEndStore)
	if !ok || len(ids) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := ts.SettleCrewUpdates(ctx, ids); err != nil {
		log.Printf("turns: %s", errkind.Of(err))
	}
}

// deliverCrewWakeLocal wakes a captain (or an integration thread) with crew updates on this server, and
// reports whether that started a turn. A new turn or a queued message takes the stored updates along in
// its transaction. When it fails for now, they stay stored and sendLeftCrewUpdates tries again.
func (c *Coordinator) deliverCrewWakeLocal(botID, message string, source *protocol.MessageSource) (started bool) {
	ctx, cancel := context.WithTimeout(context.Background(), crewDeliveryTimeout)
	defer cancel()

	wants, err := c.wantsCrewWake(ctx, botID)
	if err == nil && !wants {
		c.settleCrewUpdates(storedUpdateIDs(source))
		return false
	}
	var parts []crewWakePart
	if err == nil {
		var bot protocol.Thread
		if bot, err = c.store.GetThread(ctx, botID); err == nil {
			parts, err = c.crewWakeParts(ctx, bot, source)
		}
		for _, p := range parts {
			if p.starts {
				started = c.deliverCrewPart(ctx, botID, message, p) || started
			} else if waitErr := c.noteCrewUpdates(ctx, bot, p.source); waitErr != nil {
				err = waitErr
			}
		}
	}
	if err != nil {
		log.Printf("thread %s: crew update not delivered yet: %s", botID, errkind.Of(err))
	}
	return started
}

// deliverCrewPart delivers updates that act for the same person.
func (c *Coordinator) deliverCrewPart(ctx context.Context, botID, message string, part crewWakePart) (started bool) {
	source := part.source
	var res SendResult
	var err error
	for try := 1; err == nil; try++ { // again without the updates that another server delivered meanwhile
		var left *protocol.MessageSource
		if left, err = c.withoutDelivered(ctx, source); err != nil {
			break
		}
		if source != nil && len(source.Items) > 0 {
			if len(left.Items) > 0 {
				left, message = c.reportCrewWake(ctx, botID, left)
			}
			if len(left.Items) == 0 {
				return false
			}
			source = left
		}
		var held bool
		if held, err = c.holdCrewUpdate(ctx, botID, source, part); held {
			return false // stored, and settled with it
		}
		if err == nil {
			res, err = c.SendOrSteer(ctx, botID, StartTurnInput{Message: message, UserID: part.userID, AutoWake: true, Source: source}.CausedAs(part.cause))
		}
		if err == nil {
			break
		}
		if errors.Is(err, db.ErrCrewUpdateGone) && try < 3 {
			err = nil
		}
	}
	switch {
	case queuedRunUnsendable(err):
		c.settleCrewUpdates(storedUpdateIDs(source))
	case err != nil:
		log.Printf("thread %s: crew update not delivered yet: %s", botID, errkind.Of(err))
	case res.Steer != nil:
		c.settleCrewUpdates(storedUpdateIDs(source)) // the running turn has them
	}
	return err == nil && res.Turn != nil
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
	ts, ok := c.store.(TurnEndStore)
	ids := storedUpdateIDs(source)
	if !ok || len(ids) == 0 {
		return source, nil
	}
	left, err := ts.CrewUpdatesLeft(ctx, ids)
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
		evs = append(evs, crewWakeEvent{UpdateID: item.UpdateID, TurnID: item.TurnID, ThreadID: item.ThreadID, Code: item.ThreadCode, Title: item.Title, Status: item.Status,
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
