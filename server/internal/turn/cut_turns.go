package turn

import (
	"context"
	"log"
	"math"
	"time"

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
	EndCutTurn(ctx context.Context, turnID string, status protocol.TurnStatus, code, message string, durationMS *int64, agentStopped bool) error
	SendAfterCut(ctx context.Context, threadID, cutTurnID string) (bool, error)
	AgentMayStillRun(ctx context.Context, threadID string, turnIndex int) (bool, error)
}

// noteAfterCut returns afterCutNote when the last turn before turnIndex was cut and its agent may still run.
func (c *Coordinator) noteAfterCut(ctx context.Context, threadID string, turnIndex int, message string) string {
	cs, ok := c.store.(cutTurnStore)
	if !ok || harness.IsSlashCommand(message) {
		return ""
	}
	may, err := cs.AgentMayStillRun(ctx, threadID, turnIndex)
	if err != nil {
		log.Printf("thread %s: was its last run cut? %v", threadID, err)
	}
	if err == nil && !may {
		return ""
	}
	return afterCutNote
}

const anyTurn = math.MaxInt32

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
