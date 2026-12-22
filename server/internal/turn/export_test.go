package turn

import (
	"context"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// SetCheckoutRetryBackoffForTest shortens the pause before a sandbox clone or fetch retry
// (TON-212) and returns the restore func.
func SetCheckoutRetryBackoffForTest(d time.Duration) func() {
	old := checkoutRetryBackoff
	checkoutRetryBackoff = d
	return func() { checkoutRetryBackoff = old }
}

// SetReconnectNoticeDelay changes when c's chats say "Reconnecting".
func (c *Coordinator) SetReconnectNoticeDelay(d time.Duration) {
	c.cfgMu.Lock()
	c.reconnectNotice = d
	c.cfgMu.Unlock()
}

// CompleteOutOfTurnForTest is the call that summarizes a conversation.
func (c *Coordinator) CompleteOutOfTurnForTest(ctx context.Context, th protocol.Thread, prompt string) (string, error) {
	return c.completeOutOfTurn(ctx, th, prompt)
}

// SetProjectVariablePausesForTest shortens the waits between reads of a project's variables.
func SetProjectVariablePausesForTest(d time.Duration) func() {
	old := projectVariablePauses
	projectVariablePauses = []time.Duration{d, d}
	return func() { projectVariablePauses = old }
}

// SetStoreForTest replaces the store before any turn runs.
func (c *Coordinator) SetStoreForTest(s Store) { c.store = s }
