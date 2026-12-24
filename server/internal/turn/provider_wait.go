package turn

import (
	"context"
	"net/http"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// shownWait is the shortest wait the chat mentions. A shorter one is over before anybody wonders.
const shownWait = 10 * time.Second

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
	var ev protocol.StreamEvent
	switch {
	case status < http.StatusMultipleChoices && n.Retrying() != nil:
		over := false
		ev = protocol.StreamEvent{Type: "turn_waiting", TurnID: turnID, Retrying: &over}
	case status >= http.StatusBadRequest && (wait >= shownWait || n.Retrying() != nil): // a shown wait is followed by what comes next
		ev = harness.RetryingEvent(turnID, "", status, wait)
	default:
		return
	}
	go func() {
		select {
		case <-m.done:
		default:
			_, _ = n.Emit(context.Background(), ev)
		}
	}()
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
