package turn

import (
	"context"
	"encoding/json"
	"log"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// maxHeldBytes is how much of one turn waits in memory while the database is away, and at most one event more.
// After that the agent waits: its output is not read any further, so nothing is lost.
var maxHeldBytes = 4 << 20

// heldGap is the longest time between two tries to store what waits.
const heldGap = time.Second

// emitted is an event and what is stored with it.
type emitted struct {
	ev    protocol.StreamEvent
	at    time.Time
	usage *protocol.UsageSnapshot
	quota *protocol.QuotaStatus
	size  int
	tried bool // it may be in the log: the connection broke before the answer
}

// heldEvents are a turn's events that the database has not taken yet, oldest first (TON-374). They are only in
// this server's memory. emitMu guards them.
type heldEvents struct {
	events   []*emitted
	bytes    int
	startSeq int64      // the thread's last event before this turn, or an older one
	changed  *sync.Cond // fewer events wait
}

// waitForRoom keeps whoever brings the next event waiting while too much is held. Callers hold emitMu.
func (n *Normalizer) waitForRoom() {
	for n.held.bytes >= maxHeldBytes {
		n.held.changed.Wait()
	}
}

// hold keeps an event until the database is back. Callers hold emitMu.
func (n *Normalizer) hold(e *emitted) {
	raw, _ := json.Marshal(e.ev)
	e.size = len(raw)
	n.held.events, n.held.bytes = append(n.held.events, e), n.held.bytes+e.size
	if len(n.held.events) > 1 {
		return
	}
	log.Printf("turn %s (thread %s): the database is away, its events wait in memory", n.turnID, n.threadID)
	go func() {
		for wait := heldGap / 16; !n.storeHeld(context.Background()); wait = min(2*wait, heldGap) {
			time.Sleep(wait)
		}
	}()
}

// storeHeld stores what waits, in its order, and reports whether nothing waits any more.
func (n *Normalizer) storeHeld(ctx context.Context) bool {
	for stored, refused := 0, 0; ; stored++ {
		n.emitMu.Lock()
		if len(n.held.events) == 0 {
			n.emitMu.Unlock()
			if stored > 0 {
				log.Printf("turn %s (thread %s): the database is back, %d events are stored and %d refused", n.turnID, n.threadID, stored-refused, refused)
			}
			return true
		}
		e := n.held.events[0]
		_, err := n.storeEvent(ctx, e)
		if db.Away(err) || ctx.Err() != nil {
			n.emitMu.Unlock()
			return false
		}
		if err != nil {
			refused++ // its thread is gone, for example
		}
		n.held.events, n.held.bytes = n.held.events[1:], n.held.bytes-e.size
		n.held.changed.Broadcast()
		n.emitMu.Unlock()
	}
}

// waitHeld returns when nothing waits any more.
func (n *Normalizer) waitHeld() {
	n.emitMu.Lock()
	defer n.emitMu.Unlock()
	for len(n.held.events) > 0 {
		n.held.changed.Wait()
	}
}

// WaitStored returns when everything emitted so far is stored and the database answers.
func (n *Normalizer) WaitStored() {
	for {
		n.waitHeld()
		if _, err := n.store.GetTurn(context.Background(), n.turnID); !db.Away(err) {
			return
		}
		time.Sleep(heldGap / 4)
	}
}

// timedEvents is the optional Store extension (satisfied by *db.DB) that keeps the time an event happened and
// stores an event once, however often it is tried.
type timedEvents interface {
	AppendEventAt(ctx context.Context, threadID, turnID, eventType string, payload any, at time.Time) (protocol.ThreadEventRecord, error)
	AppendEventAgain(ctx context.Context, threadID, turnID, eventType string, payload any, at time.Time, afterSeq int64) (protocol.ThreadEventRecord, error)
}

// appendEvent puts an event into the log, once. Callers hold emitMu.
func (n *Normalizer) appendEvent(ctx context.Context, e *emitted) (rec protocol.ThreadEventRecord, err error) {
	if !e.tried {
		n.mu.Lock()
		e.ev = n.blocks.AssignBlockID(e.ev)
		n.mu.Unlock()
	}
	s, ok := n.store.(timedEvents)
	switch {
	case !ok:
		rec, err = n.store.AppendEvent(ctx, n.threadID, e.ev.TurnID, e.ev.Type, e.ev)
	case e.tried:
		rec, err = s.AppendEventAgain(ctx, n.threadID, e.ev.TurnID, e.ev.Type, e.ev, e.at, max(n.lastSeq, n.held.startSeq))
	default:
		rec, err = s.AppendEventAt(ctx, n.threadID, e.ev.TurnID, e.ev.Type, e.ev, e.at)
	}
	e.tried = err != nil
	return rec, err
}
