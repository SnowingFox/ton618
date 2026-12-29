package turn

import (
	"context"
	"fmt"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// A cloud sandbox runs only so long without a pause (TON-418). Its turns then end with that reason, push their branch and
// let the sandbox go, which pauses it.

type cloudTurnEnder struct{ c *Coordinator }

func (e cloudTurnEnder) EndTurns(nodeID string, limit sandbox.RunLimit) {
	for _, m := range e.c.turnsOnNode(nodeID) {
		if !m.runLimit.CompareAndSwap(nil, &limit) {
			continue // it is ending
		}
		m.cancelCtx()
		if active := e.c.harnessTurn(m); active != nil {
			go func() { _ = active.Cancel(context.Background()) }()
		}
	}
}

// overRunLimit is why the turn was ended, unless somebody pressed Stop or the server stops.
func (m *managedTurn) overRunLimit() (turnFailureResult, bool) {
	limit := m.runLimit.Load()
	if limit == nil || m.stopped.Load() || m.shutdown.Load() {
		return turnFailureResult{}, false
	}
	if limit.NoCredits {
		return turnFailureResult{Code: protocol.CloudErrOutOfCredits, Sanitized: true,
			Message: "The credits of this workspace are used up, so the agent stopped. The files are kept. Send a message after a top-up to continue."}, true
	}
	where := "A cloud sandbox"
	if limit.Free {
		where = "On free Cloud time a sandbox"
	}
	return turnFailureResult{Code: protocol.CloudErrRunLimit, Sanitized: true,
		Message: where + " runs for at most " + runLength(limit.Max) + " without a pause, so the agent stopped. The files are kept. Send a message to continue."}, true
}

func runLength(d time.Duration) string {
	n, unit := int64(d/time.Minute), "minute"
	if d >= time.Hour && d%time.Hour == 0 {
		n, unit = int64(d/time.Hour), "hour"
	}
	if n != 1 {
		unit += "s"
	}
	return fmt.Sprintf("%d %s", n, unit)
}
