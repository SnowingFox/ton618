package harness

// Idle-waiting signal: after an intermediate `result`, the main agent is idle and Claude Code
// only waits for background tasks to send `<task-notification>` wakeups. turn_waiting
// {waitingOn: N} lets the UI say "Waiting for N tasks" instead of "Working…"; clients clear it
// on the next main-agent stream event, and a count of 0 clears it explicitly.
//
// Only Claude Code has this phase. Codex ends its turn at turn/completed and OpenCode's
// session/prompt returns only after its subagents finish (see codex.go / opencode.go), so
// neither emits turn_waiting.

import "github.com/SnowingFox/ton618/server/internal/protocol"

func (t *claudeActiveTurn) countActiveBackgroundTasksLocked() int {
	n := 0
	for _, task := range t.activeTasks {
		if t.isWaitedOnTaskLocked(task) {
			n++
		}
	}
	return n
}

// countActiveTrueBackgroundTasksLocked counts open tasks confirmed to run asynchronously
// in the background (excluding foreground Agent calls that abort if the main turn stops).
func (t *claudeActiveTurn) countActiveTrueBackgroundTasksLocked() int {
	n := 0
	for id, task := range t.activeTasks {
		if t.bgTasks[id] && t.isWaitedOnTaskLocked(task) {
			n++
		}
	}
	return n
}

func (t *claudeActiveTurn) emitTurnWaiting(n int) {
	t.cb.emit(protocol.StreamEvent{Type: "turn_waiting", TurnID: t.req.TurnID, WaitingOn: &n})
}

// markMainAgentActive ends the idle-waiting phase (the main agent produced output again).
func (t *claudeActiveTurn) markMainAgentActive() {
	t.stateMu.Lock()
	t.waitingOn = 0
	t.stateMu.Unlock()
}

// refreshWaitingSignal re-emits turn_waiting when the number of open background tasks changes
// while the main agent is still idle-waiting.
func (t *claudeActiveTurn) refreshWaitingSignal() {
	t.stateMu.Lock()
	if !t.sawResult || t.waitingOn == 0 {
		t.stateMu.Unlock()
		return
	}
	n := t.countActiveBackgroundTasksLocked()
	if n == t.waitingOn {
		t.stateMu.Unlock()
		return
	}
	t.waitingOn = n
	t.stateMu.Unlock()
	t.emitTurnWaiting(n)
}
