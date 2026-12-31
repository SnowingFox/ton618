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

// SetAgentExitWait changes how long the end of a cut turn waits for its agent, and returns the restore func.
func SetAgentExitWait(d time.Duration) func() {
	old := agentExitWait
	agentExitWait = d
	return func() { agentExitWait = old }
}

// PressStop is a Stop whose turn is still ending when the server stops.
func PressStop(c *Coordinator, threadID string) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	c.active[threadID].stopped.Store(true)
}

// SteerFromChat is a chat message that the thread's running turn has taken.
func SteerFromChat(c *Coordinator, threadID string) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	c.active[threadID].rememberSteerSource("s1", &protocol.MessageSource{Kind: protocol.MessageSourceConnector, Via: "lark", ConversationID: "c1"})
}

// WaitReported waits until the turn that runs in the thread has ended and has told its captain. WaitThreadIdle answers a moment
// earlier, when the thread is free for the next turn: that is what its callers need.
func (c *Coordinator) WaitReported(ctx context.Context, threadID string) error {
	c.mu.RLock()
	var turns []*managedTurn
	if m := c.active[threadID]; m != nil {
		turns = append(turns, m)
	}
	for m := range c.finishing {
		if m.threadID == threadID {
			turns = append(turns, m)
		}
	}
	c.mu.RUnlock()
	for _, m := range turns {
		select {
		case <-m.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// SetMaxHeldBytes changes how much of one turn waits in memory.
func SetMaxHeldBytes(n int) (restore func()) {
	old := maxHeldBytes
	maxHeldBytes = n
	return func() { maxHeldBytes = old }
}

// SetReconnectNoticeDelay changes when c's chats say "Reconnecting".
func (c *Coordinator) SetReconnectNoticeDelay(d time.Duration) {
	c.cfgMu.Lock()
	c.reconnectNotice = d
	c.cfgMu.Unlock()
}

// SweepQueues is one round of RunQueueSweeper that doesn't wait for its turn among the servers.
func (c *Coordinator) SweepQueues(ctx context.Context) { c.SweepQueuesAfter(ctx, 0) }

// SweepQueuesAfter is one round, only when the last one on any server is at least gap ago.
func (c *Coordinator) SweepQueuesAfter(ctx context.Context, gap time.Duration) {
	c.sweepQueues(ctx, map[string]time.Time{}, gap)
}

// SendLeftCrewUpdates and RetryTurnEnds are the other parts of a round.
func (c *Coordinator) SendLeftCrewUpdates(ctx context.Context) { c.sendLeftCrewUpdates(ctx) }
func (c *Coordinator) RetryTurnEnds(ctx context.Context)       { c.retryTurnEnds(ctx) }

// CompleteOutOfTurnForTest is the call that summarizes a conversation.
func (c *Coordinator) CompleteOutOfTurnForTest(ctx context.Context, th protocol.Thread, prompt string) (string, error) {
	return c.completeOutOfTurn(ctx, th, prompt)
}

// SaveCrewTurnEnd saves how a crew turn ended, now, and passes it on.
func (c *Coordinator) SaveCrewTurnEnd(ctx context.Context, tr protocol.TurnRecord, tell string) error {
	u, err := c.storeCrewUpdate(ctx, turnEnd{threadID: tr.ThreadID, turnID: tr.ID, turnIndex: tr.TurnIndex, tell: tell})
	if err == nil && u != nil {
		c.sendCrewUpdate(ctx, *u)
	}
	return err
}

// TellCutCrewNow is TellCutCrew without the wait.
func (c *Coordinator) TellCutCrewNow(ctx context.Context) error { return c.tellCutCrew(ctx, 0) }

// ReportCrewProgress is something that happens while tr runs.
func (c *Coordinator) ReportCrewProgress(ctx context.Context, captainID string, tr protocol.TurnRecord, status string) {
	c.enqueueCrewWake(ctx, protocol.Thread{ID: tr.ThreadID}, captainID, crewWakeEvent{TurnIndex: tr.TurnIndex, TurnID: tr.ID, Status: status})
}

// SetProjectVariablePausesForTest shortens the waits between reads of a project's variables.
func SetProjectVariablePausesForTest(d time.Duration) func() {
	old := projectVariablePauses
	projectVariablePauses = []time.Duration{d, d}
	return func() { projectVariablePauses = old }
}

// SetStoreForTest replaces the store before any turn runs.
func (c *Coordinator) SetStoreForTest(s Store) { c.store = s }

// AutoWakes is how many turns botID's thread has started on crew updates since a person wrote.
func (c *Coordinator) AutoWakes(botID string) int { return c.crewWaker.ConsecutiveCount(botID) }

// WaitCrewWakes returns when no delivery is under way.
func (c *Coordinator) WaitCrewWakes(ctx context.Context) { c.crewWaker.Wait(ctx) }

// ResetAutoWakes is what a person's message does to the cap on wakes without one.
func (c *Coordinator) ResetAutoWakes(botID string) { c.crewWaker.ResetBot(botID) }

// SetGitWaitForTest shortens the wait for a Git host, and returns the restore func.
func SetGitWaitForTest(pause, limited, most time.Duration) func() {
	p, l, m, k := gitWaitPauses, gitWaitLimited, gitWaitMax, gitWaitLook
	gitWaitPauses, gitWaitLimited, gitWaitMax, gitWaitLook = []time.Duration{pause}, limited, most, 20*time.Millisecond
	return func() { gitWaitPauses, gitWaitLimited, gitWaitMax, gitWaitLook = p, l, m, k }
}

// GitWaitTimes are the real pauses and the longest wait.
func GitWaitTimes() ([]time.Duration, time.Duration, time.Duration) {
	return gitWaitPauses, gitWaitLimited, gitWaitMax
}

// SetPlaceWaitForTest shortens the wait for a place, and returns the restore func.
func SetPlaceWaitForTest(try, most time.Duration) func() {
	t, m, n, c := placeWaitTry, placeWaitMax, placeWaitNoRoom, placeWaitMoney
	placeWaitTry, placeWaitMax, placeWaitNoRoom, placeWaitMoney = try, most, try, try
	return func() { placeWaitTry, placeWaitMax, placeWaitNoRoom, placeWaitMoney = t, m, n, c }
}

// SetDeviceWaitForTest shortens the wait for a computer, and returns the restore func.
func SetDeviceWaitForTest(look, most time.Duration) func() {
	l, m := deviceWaitLook, deviceWaitMax
	deviceWaitLook, deviceWaitMax = look, most
	return func() { deviceWaitLook, deviceWaitMax = l, m }
}
