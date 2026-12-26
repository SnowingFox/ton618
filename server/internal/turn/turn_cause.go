package turn

import (
	"context"
	"fmt"
	"log"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// How the person who caused a turn was signed in (TON-528). Nothing here decides anything by it: it is stored with the turn
// and in its tokens for whoever asks. While the turn runs it only gets weaker.

// Cause is who caused input, and how.
func (in StartTurnInput) Cause() protocol.Cause {
	return protocol.Cause{By: in.CausedBy, Via: in.CausedVia, Directly: in.CausedDirectly}
}

// CausedAs is input with its cause set.
func (in StartTurnInput) CausedAs(c protocol.Cause) StartTurnInput {
	in.CausedBy, in.CausedVia, in.CausedDirectly = c.By, c.Via, c.Directly
	return in
}

// turnCauseStore is the Store extension that keeps a weaker cause (*db.DB).
type turnCauseStore interface {
	WeakenTurnCause(ctx context.Context, turnID string, c protocol.Cause) error
}

var _ turnCauseStore = (*db.DB)(nil)

// turnTokenWeakener is the TurnTokenIssuer extension that gives a turn's live tokens a weaker cause (*auth.Service).
type turnTokenWeakener interface {
	WeakenTurnTokens(ctx context.Context, turnID string, c protocol.Cause) error
}

var _ turnTokenWeakener = (*auth.Service)(nil)

// letCauseJoin is called before input that joined caused becomes part of m: from then on m can do what that input says. When
// the weaker cause can't be stored, the input is refused, and what can wait goes into the queue.
func (c *Coordinator) letCauseJoin(ctx context.Context, m *managedTurn, joined protocol.Cause) error {
	if m == nil {
		return nil
	}
	m.causeMu.Lock()
	defer m.causeMu.Unlock()
	next := m.cause.With(joined)
	if next == m.cause {
		return nil
	}
	c.mu.RLock()
	turnID := m.turnID
	c.mu.RUnlock()
	c.cfgMu.RLock()
	tokens := c.turnTokens
	c.cfgMu.RUnlock()
	var err error
	if st, ok := c.store.(turnCauseStore); ok {
		err = st.WeakenTurnCause(ctx, turnID, next)
	}
	if w, ok := tokens.(turnTokenWeakener); ok && err == nil {
		err = w.WeakenTurnTokens(ctx, turnID, next)
	}
	if err != nil {
		log.Printf("turn %s: its weaker cause is not stored: %s", turnID, errkind.Of(err))
		return fmt.Errorf("%w: how it was sent can't be stored now", harness.ErrInputRefused)
	}
	m.cause = next
	return nil
}

// causeNow is the cause of m at this moment.
func (m *managedTurn) causeNow() protocol.Cause {
	m.causeMu.Lock()
	defer m.causeMu.Unlock()
	return m.cause
}

// letInteractionJoin is letCauseJoin for an answer or a decision that turnID waits for. When that isn't the thread's running
// turn, nobody waits for it any more, and the one that runs stays as it is.
func (c *Coordinator) letInteractionJoin(ctx context.Context, threadID, turnID string) error {
	c.mu.RLock()
	m := c.active[threadID]
	runs := m != nil && m.turnID == turnID
	c.mu.RUnlock()
	if !runs {
		return fmt.Errorf("%w: turn %s has ended", ErrPendingNotFound, turnID)
	}
	return c.letCauseJoin(ctx, m, auth.CauseOf(ctx))
}

// causeOfPerson is the cause in ctx when it is person's, else only that it was them.
func causeOfPerson(ctx context.Context, person string) protocol.Cause {
	if c := auth.CauseOf(ctx); c.By == person {
		return c
	}
	return protocol.Cause{By: person}.Checked()
}
