package turn

import (
	"context"
	"fmt"
	"log"
	"slices"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// agentExitWait is how long the end of a cut turn waits for its agent. One that is asked to stop has
// target.DefaultGracePeriod before it is killed, and a killed one proves nothing.
var agentExitWait = 6 * time.Second

// afterCutNote is what the agent of the next turn is told, whoever starts it.
const afterCutNote = `[The last run in this thread was cut when the ton618 server stopped. Something of it may still run: a command, a dev server, a test database. Look before you repeat or start anything again.]

`

// cutTurnStore is the optional Store extension (satisfied by *db.DB) for turns a server stop or crash cut.
type cutTurnStore interface {
	EndCutTurn(ctx context.Context, turnID string, status protocol.TurnStatus, code, message string, durationMS *int64, agentStopped bool, goOn db.GoOn) error
	DontContinue(ctx context.Context, threadID string) error
	SendAfterCut(ctx context.Context, threadID, cutTurnID string) (bool, error)
	WarnAfterCut(ctx context.Context, threadID string) (bool, error)
	WarnedAfterCut(ctx context.Context, threadID string) error
}

// noteAfterCut returns afterCutNote when the last run was cut and its agent may still work. A slash command has
// no place for it: the note stays for the next message.
func (c *Coordinator) noteAfterCut(ctx context.Context, threadID, message string) string {
	cs, ok := c.store.(cutTurnStore)
	if !ok || harness.IsSlashCommand(message) {
		return ""
	}
	warn, err := cs.WarnAfterCut(ctx, threadID)
	if err != nil {
		log.Printf("thread %s: was its last run cut? %s", threadID, errkind.Of(err))
	} else if !warn {
		return ""
	}
	return afterCutNote
}

// agentWasTold takes the note away once an agent runs with it.
func (c *Coordinator) agentWasTold(ctx context.Context, threadID, note string) {
	if cs, ok := c.store.(cutTurnStore); ok && note != "" {
		if err := cs.WarnedAfterCut(ctx, threadID); err != nil {
			log.Printf("thread %s: the next agent is told about the cut run again: %s", threadID, errkind.Of(err))
		}
	}
}

// SendAfterCut starts the messages that wait behind a cut turn: a person has looked at what it did. False:
// nothing waits behind that turn (any more).
func (c *Coordinator) SendAfterCut(ctx context.Context, threadID, cutTurnID string) (bool, error) {
	cs, ok := c.store.(cutTurnStore)
	if !ok {
		return false, ErrQueueUnavailable
	}
	sent, err := cs.SendAfterCut(ctx, threadID, cutTurnID)
	if err != nil || !sent {
		return false, err
	}
	c.NotifyQueueChanged(ctx, threadID)
	go c.DrainThreadQueue(context.WithoutCancel(ctx), threadID)
	return true, nil
}

// SetContinueAfterRestart: threads whose turns this server cuts when it stops go on by themselves.
func (c *Coordinator) SetContinueAfterRestart(on bool) { c.goesOn.Store(on) }

// goOnAs says who the thread of a turn that this server cuts goes on as. Not when somebody pressed Stop, not
// when a chat waits for the turn's answer, and not when the agent had not begun: then its message may never
// have reached it, and Retry sends that again.
func (c *Coordinator) goOnAs(m *managedTurn, targetID string) db.GoOn {
	fromChat := slices.ContainsFunc(m.allSteerSources(), func(s *protocol.MessageSource) bool {
		return s.Kind == protocol.MessageSourceConnector || s.ConversationID != ""
	})
	if !c.goesOn.Load() || fromChat || !m.normalizer.HasVisibleOutput() {
		return db.GoOn{}
	}
	return db.GoOn{UserID: m.actingUser, TargetID: targetID, Stopped: &m.stopped}
}

// dontContinue is part of Stop: whoever stops a thread does not want it to go on by itself either. The marks
// come first. A server that is just writing the end of a cut turn looks at them under the thread's lock, and
// what it wrote before that is removed here.
func (c *Coordinator) dontContinue(ctx context.Context, threadID string) error {
	c.mu.RLock()
	if m := c.active[threadID]; m != nil {
		m.stopped.Store(true)
	}
	for _, e := range c.unwritten {
		if e.threadID == threadID && e.goOn.Stopped != nil {
			e.goOn.Stopped.Store(true)
		}
	}
	c.mu.RUnlock()
	cs, ok := c.store.(cutTurnStore)
	if !ok {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second) // Stop itself must not wait for a database that is away
	defer cancel()
	if err := cs.DontContinue(ctx, threadID); err != nil {
		return fmt.Errorf("the thread may go on by itself after a restart: %w", err)
	}
	return nil
}

// CountAutoWake takes one slot of a captain's automatic wakes.
func (c *Coordinator) CountAutoWake(captainID string) { c.crewWaker.count(captainID) }
