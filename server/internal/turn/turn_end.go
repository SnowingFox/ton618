package turn

import (
	"context"
	"errors"
	"log"
	"maps"
	"slices"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// turnEnd is how a turn ended, what its thread is afterwards, and what its captain hears about it.
type turnEnd struct {
	threadID, turnID string
	turnIndex        int
	status           protocol.TurnStatus
	code, message    string
	durationMS       int64
	thread           protocol.ThreadStatus
	tell, summary    string          // the crew update's status ("" = none, or it is stored) and text
	answers          []db.ChatAnswer // for the chats that wrote to the turn
	cut              bool            // this server ended it because it stops
	agentStopped     bool            // cut, and its agent has ended
	goOn             db.GoOn         // cut, and its thread goes on by itself
	events           *Normalizer
}

const turnEndTries = 3

// chatAnswerStore is the optional Store extension (satisfied by *db.DB) that keeps what turns have to say in
// chats. Whichever server is connected to the chat sends it (connectors.Manager).
type chatAnswerStore interface {
	EndTurnWithAnswers(ctx context.Context, turnID string, status protocol.TurnStatus, code, message string, durationMS *int64, answers []db.ChatAnswer) error
}

// writeTurnEnd stores the crew update, and then how the turn ended with its answers for chats. It returns the update for
// sendCrewUpdate. While something can't be stored, the turn counts as running in the database: a hold is
// not ready, and the thread's queue waits. The queue sweeper tries again.
func (c *Coordinator) writeTurnEnd(ctx context.Context, e turnEnd) (update *db.CrewUpdate) {
	e = e.withoutTokens()
	for try := 1; ; try++ {
		u, err := c.storeTurnEnd(ctx, &e)
		if u != nil {
			update = u
		}
		if err == nil {
			return update
		}
		if try == turnEndTries {
			log.Printf("turn %s (thread %s): its end is not saved yet: %s", e.turnID, e.threadID, errkind.Of(err))
			c.mu.Lock()
			c.unwritten[e.turnID] = e
			c.mu.Unlock()
			return update
		}
		time.Sleep(time.Duration(try) * 100 * time.Millisecond)
	}
}

var errEventsWait = errors.New("events of the turn wait for the database")

func (c *Coordinator) storeTurnEnd(ctx context.Context, e *turnEnd) (update *db.CrewUpdate, err error) {
	if !e.events.storeHeld(ctx) {
		return nil, errEventsWait // the next turn starts after the end is stored, so what belongs before it comes first
	}
	if e.tell != "" {
		if update, err = c.storeCrewUpdate(ctx, *e); err != nil {
			return nil, err
		}
		e.tell = ""
	}
	if as, ok := c.store.(chatAnswerStore); ok && len(e.answers) > 0 {
		if err := as.EndTurnWithAnswers(ctx, e.turnID, e.status, e.code, e.message, &e.durationMS, e.answers); err != nil && !errors.Is(err, db.ErrNotFound) {
			return update, err
		}
		c.cfgMu.RLock()
		onAnswers := c.onChatAnswers
		c.cfgMu.RUnlock()
		if onAnswers != nil {
			onAnswers()
		}
		return update, nil
	}
	if cs, ok := c.store.(cutTurnStore); ok && e.cut {
		if err := cs.EndCutTurn(ctx, e.turnID, e.status, e.code, e.message, &e.durationMS, e.agentStopped, e.goOn); err != nil && !errors.Is(err, db.ErrNotFound) {
			return update, err
		}
		if !e.agentStopped {
			c.NotifyQueueChanged(ctx, e.threadID)
		}
		return update, nil
	}
	if _, err := c.store.UpdateTurnStatus(ctx, e.turnID, e.status, e.code, e.message, &e.durationMS); err != nil && !errors.Is(err, db.ErrNotFound) {
		return update, err
	}
	return update, nil
}

func (c *Coordinator) unwrittenEnds() []turnEnd {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return slices.Collect(maps.Values(c.unwritten))
}

func (c *Coordinator) retryTurnEnds(ctx context.Context) {
	c.retryEndsMu.Lock()
	defer c.retryEndsMu.Unlock()
	for _, e := range c.unwrittenEnds() {
		update, err := c.storeTurnEnd(ctx, &e)
		c.mu.Lock()
		if c.unwritten[e.turnID] = e; err == nil {
			delete(c.unwritten, e.turnID)
		}
		c.mu.Unlock()
		if update != nil {
			c.sendCrewUpdate(ctx, *update)
		}
		if ts, ok := c.store.(TurnEndStore); ok && err == nil {
			_ = ts.SetThreadStatusAfter(ctx, e.threadID, e.turnID, e.thread)
			c.broadcastThreadSnapshot(ctx, e.threadID)
		}
	}
}

// endUnwritten reports whether the thread's turn has ended here and that is not saved yet.
func (c *Coordinator) endUnwritten(threadID string) bool {
	return slices.ContainsFunc(c.unwrittenEnds(), func(e turnEnd) bool { return e.threadID == threadID })
}

// unsavedUpdates is how many crew updates are only in this server's memory.
func (c *Coordinator) unsavedUpdates() (n int) {
	for _, e := range c.unwrittenEnds() {
		if e.tell != "" {
			n++
		}
	}
	return n
}

// logLostUpdates names what a stopping server could not save.
func (c *Coordinator) logLostUpdates() {
	for _, e := range c.unwrittenEnds() {
		if e.tell != "" {
			log.Printf("thread %s: LOST: its captain was not told that turn %s ended (%s), because that could not be saved", e.threadID, e.turnID, e.tell)
		}
		if len(e.answers) > 0 {
			log.Printf("thread %s: LOST: the answer of turn %s to its chat could not be saved", e.threadID, e.turnID)
		}
	}
}
