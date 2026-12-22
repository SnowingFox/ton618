package turn

import (
	"context"
	"log"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// What the continue after a server restart (TON-374, internal/api/restart_continue.go) needs from here.

// AgentAPIURL is the TON618_API_URL that agents on a local target get.
func (c *Coordinator) AgentAPIURL(tgt protocol.ExecutionTarget) string {
	if v := strings.TrimSpace(tgt.Env["TON618_API_URL"]); v != "" {
		return v
	}
	return ResolveWorkspaceAPIURL(c.serverAPIURLSnapshot(), tgt.Kind)
}

// continueStore is the optional Store extension (satisfied by *db.DB) behind stopContinue.
type continueStore interface {
	StopContinue(ctx context.Context, threadID, turnID string) (bool, error)
}

// stopContinue: whoever stops a thread does not want it to go on by itself after a restart either.
func (c *Coordinator) stopContinue(ctx context.Context, threadID, turnID string) {
	st, ok := c.store.(continueStore)
	if !ok {
		return
	}
	saveCtx, cancel := context.WithTimeout(ctx, 2*time.Second) // Stop itself must not wait for a database that is away
	defer cancel()
	waited, err := st.StopContinue(saveCtx, threadID, turnID)
	if err != nil {
		log.Printf("thread %s: it may go on by itself after a restart although it was stopped: %v", threadID, err)
	}
	if waited {
		c.broadcastThreadSnapshot(ctx, threadID)
	}
}

// CountAutoWake takes one slot of a captain's automatic wakes.
func (c *Coordinator) CountAutoWake(captainID string) { c.crewWaker.count(captainID) }
