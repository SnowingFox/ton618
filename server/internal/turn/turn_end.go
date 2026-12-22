package turn

import (
	"context"
	"errors"
	"log"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// turnEnd is how a turn ended, and what its thread is afterwards.
type turnEnd struct {
	threadID, turnID string
	status           protocol.TurnStatus
	code, message    string
	durationMS       int64
	thread           protocol.ThreadStatus
}

// writeTurnEnd stores how a turn ended. While that fails, the turn still counts as running in the
// database: its thread's queue waits and a hold is not ready. The queue sweeper tries again, and after a
// restart the start-up check ends the turn.
func (c *Coordinator) writeTurnEnd(ctx context.Context, e turnEnd) {
	_, err := c.store.UpdateTurnStatus(ctx, e.turnID, e.status, e.code, e.message, &e.durationMS)
	if err == nil || errors.Is(err, db.ErrNotFound) {
		return
	}
	log.Printf("turn %s (thread %s): its end is not stored yet: %v", e.turnID, e.threadID, err)
	c.mu.Lock()
	c.unwritten[e.turnID] = e
	c.mu.Unlock()
}

func (c *Coordinator) retryTurnEnds(ctx context.Context) {
	c.mu.RLock()
	ends := make([]turnEnd, 0, len(c.unwritten))
	for _, e := range c.unwritten {
		ends = append(ends, e)
	}
	c.mu.RUnlock()
	for _, e := range ends {
		if _, err := c.store.UpdateTurnStatus(ctx, e.turnID, e.status, e.code, e.message, &e.durationMS); err != nil && !errors.Is(err, db.ErrNotFound) {
			return // the database is still away
		}
		c.mu.Lock()
		delete(c.unwritten, e.turnID)
		c.mu.Unlock()
		if !c.IsTurnActive(e.threadID) {
			_ = c.store.UpdateThreadStatus(ctx, e.threadID, e.thread)
			c.broadcastThreadSnapshot(ctx, e.threadID)
		}
	}
}
