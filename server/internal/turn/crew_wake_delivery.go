package turn

import (
	"context"
	"errors"
	"log"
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
	PutCrewUpdate(ctx context.Context, u db.CrewUpdate) error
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
// the turn ends goes through storeCrewUpdate and sendCrewUpdate.
func (c *Coordinator) maybeNotifyCaptainCrewEvent(ctx context.Context, thread protocol.Thread, status, summary string) {
	if wakeID, ok := c.crewWakeTarget(ctx, thread); ok {
		c.enqueueCrewWake(ctx, thread, db.CrewUpdate{BotID: wakeID, Status: status, Summary: lastLineSummary(summary, 180)})
	}
}

// crewWakeTarget is the thread that hears about a crew thread, when it wants to.
func (c *Coordinator) crewWakeTarget(ctx context.Context, thread protocol.Thread) (string, bool) {
	botID := strings.TrimSpace(thread.CaptainID)
	if c.crewWaker == nil || thread.IsCaptain || botID == "" {
		return "", false
	}
	bot, err := c.store.GetThread(ctx, botID)
	if err != nil || !shouldAutoWakeBot(bot) {
		return "", false
	}
	// Crew started by an integration thread (TON-75) report back to that thread, so the work
	// for a Lark conversation never lands in the captain's main chat.
	if origin := strings.TrimSpace(thread.OriginThreadID); origin != "" {
		if o, oErr := c.store.GetThread(ctx, origin); oErr == nil && !o.Archived && o.IntegrationBotID == bot.ID {
			return o.ID, true
		}
	}
	return bot.ID, true
}

func (c *Coordinator) enqueueCrewWake(ctx context.Context, thread protocol.Thread, u db.CrewUpdate) {
	ev := crewWakeEvent{
		UpdateID: u.ID,
		ThreadID: thread.ID,
		Code:     thread.Code,
		Title:    thread.Title,
		Status:   u.Status,
		Branch:   thread.Branch,
		Summary:  u.Summary,
	}
	if iss, ok := c.crewAssignedIssue(ctx, thread); ok {
		ev.IssueCode = strings.TrimSpace(iss.Code)
		ev.IssueStatus = string(iss.Status)
	}
	ev.StackParent, ev.StackBehind, ev.RestackChildren = c.crewStackState(ctx, thread)
	c.crewWaker.Enqueue(u.BotID, ev)
}

// storeCrewUpdate stores how a crew turn ended. ok is false when nobody wants to hear about it.
func (c *Coordinator) storeCrewUpdate(ctx context.Context, thread protocol.Thread, status, summary string) (u db.CrewUpdate, ok bool) {
	if fresh, err := c.store.GetThread(ctx, thread.ID); err == nil {
		thread = fresh // it may have another captain by now
	}
	botID, ok := c.crewWakeTarget(ctx, thread)
	if !ok {
		return u, false
	}
	u = db.CrewUpdate{BotID: botID, ThreadID: thread.ID, Status: status, Summary: lastLineSummary(summary, 180)}
	us, stored := c.store.(CrewUpdateStore)
	if !stored {
		return u, true
	}
	u.ID = uuid.NewString()
	var err error
	for try := range 3 {
		if try > 0 {
			time.Sleep(time.Duration(try) * 200 * time.Millisecond)
		}
		if err = us.PutCrewUpdate(ctx, u); err == nil {
			return u, true
		}
	}
	log.Printf("thread %s: %v (it is only in memory)", thread.ID, err)
	u.ID = ""
	return u, true
}

// sendCrewUpdate passes a stored update on to its captain.
func (c *Coordinator) sendCrewUpdate(ctx context.Context, u db.CrewUpdate) {
	thread, err := c.store.GetThread(ctx, u.ThreadID)
	if errors.Is(err, db.ErrNotFound) {
		c.dropCrewUpdates([]string{u.ID})
	}
	if err == nil {
		c.enqueueCrewWake(ctx, thread, u)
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
		c.sendCrewUpdate(ctx, u)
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
	res, err := c.SendOrSteer(ctx, botID, StartTurnInput{
		Message:  message,
		AutoWake: true,
		Source:   source,
	})
	switch {
	case err != nil:
		c.crewWaker.refund(botID)
		if queuedRunUnsendable(err) {
			c.dropCrewUpdates(storedUpdateIDs(source))
		} else if !errors.Is(err, db.ErrCrewUpdateGone) {
			log.Printf("thread %s: crew update not delivered yet: %v", botID, err)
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
