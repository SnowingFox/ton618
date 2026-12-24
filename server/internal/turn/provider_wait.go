package turn

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// shownWait is the shortest wait the chat mentions. A shorter one is over before anybody wonders.
const shownWait = 10 * time.Second

// modelAnswers holds the newest answer that the turn hasn't looked at yet. One at a time is handled, in the order they came:
// otherwise a wait could be shown after the answer that ended it.
type modelAnswers struct {
	mu     sync.Mutex
	newest *modelAnswer
	busy   bool
}

type modelAnswer struct {
	status int
	wait   time.Duration
	shown  protocol.StreamEvent // what the chat would say, with the time counted from now on
}

func (a *modelAnswers) add(next modelAnswer, handle func(modelAnswer)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.newest = &next
	if a.busy {
		return
	}
	a.busy = true
	go func() {
		for {
			a.mu.Lock()
			next := a.newest
			a.newest, a.busy = nil, next != nil
			a.mu.Unlock()
			if next == nil {
				return
			}
			handle(*next)
		}
	}()
}

// ModelAnswered is told how a model call of a running turn was answered, and how long the provider asked to wait. Codex keeps
// such a wait to itself, so the turn says it here, and takes it back when the model answers (TON-459). The other agents
// report their own. It never waits for the database: the answer is on its way to the agent.
func (c *Coordinator) ModelAnswered(threadID, turnID string, status int, wait time.Duration) {
	c.mu.RLock()
	m := c.active[threadID]
	var n *Normalizer
	if m != nil && m.turnID == turnID {
		n = m.normalizer
	}
	c.mu.RUnlock()
	if n == nil || n.harness != string(protocol.HarnessCodex) {
		return
	}
	m.answers.add(modelAnswer{status, wait, harness.RetryingEvent(turnID, "", status, wait)}, func(a modelAnswer) {
		ev := a.shown
		switch waits := n.Retrying() != nil; {
		case a.status < http.StatusMultipleChoices && waits:
			over := false
			ev = protocol.StreamEvent{Type: "turn_waiting", TurnID: turnID, Retrying: &over}
		case a.status >= http.StatusBadRequest && (a.wait >= shownWait || waits): // a shown wait is followed by what comes next
		default:
			return
		}
		select {
		case <-m.done:
		default:
			_, _ = n.Emit(context.Background(), ev)
		}
	})
}

// ActiveTurnRetrying is what the active turn waits for before it asks the model again, or nil.
func (c *Coordinator) ActiveTurnRetrying(threadID string) *protocol.TurnRetry {
	n, _ := c.activeTurnNormalizer(threadID)
	if n == nil {
		return nil
	}
	return n.Retrying()
}

// Retrying is the wait the turn shows, or nil.
func (n *Normalizer) Retrying() *protocol.TurnRetry {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.retrying
}

func retryOf(ev protocol.StreamEvent) *protocol.TurnRetry {
	return &protocol.TurnRetry{Attempt: ev.Attempt, MaxRetries: ev.MaxRetries, ErrorStatus: ev.ErrorStatus, RetryAt: ev.RetryAt, RetryAfterMS: ev.RetryAfterMS, Message: ev.Message}
}
