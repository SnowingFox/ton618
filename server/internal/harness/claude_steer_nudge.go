package harness

// Steer nudge: Claude Code takes a queued user message in only between model requests, so a
// steer sent while the main agent waits on a long foreground command or subagent sits in the
// queue until that tool call returns (minutes for a build, a test run or a foreground Agent;
// with parallel calls, until the slowest one returns). When a person's steer has waited
// steerNudgeGrace and the main agent is still blocked on a foreground tool call, the harness
// asks the CLI to
// move that call to the background (`background_tasks` control_request with its tool_use_id,
// the SDK form of Ctrl+B). The command or subagent keeps running and reports back later as a
// task notification; the steer reaches the model at its next request. Nothing is stopped.

import (
	"context"
	"encoding/json"
	"time"
)

// steerNudgeGrace is how long a person's steer waits on a foreground tool call before that call
// moves to the background. Short commands finish inside it and the steer lands on its own.
var steerNudgeGrace = 5 * time.Second

// claudeForegroundTask is a main-agent tool call (shell command or subagent) the main agent is
// blocked on, from Claude's `task_started` frame with is_backgrounded=false.
type claudeForegroundTask struct {
	toolUseID string
	nativeID  string
	startedAt time.Time
	// requested: a background_tasks request was sent for it (sent once).
	requested bool
}

// noteForegroundTaskFrame tracks the main agent's foreground tool calls from Claude's system
// task frames. Work inside a subagent is skipped: backgrounding the subagent itself frees the
// main agent.
func (t *claudeActiveTurn) noteForegroundTaskFrame(subtype string, raw []byte, envelopeParent string) {
	if envelopeParent != "" {
		return
	}
	var f struct {
		TaskID          string `json:"task_id"`
		ToolUseID       string `json:"tool_use_id"`
		TaskType        string `json:"task_type"`
		IsBackgrounded  *bool  `json:"is_backgrounded"`
		OwnedBySubagent bool   `json:"owned_by_subagent"`
		ParentTaskID    string `json:"parent_task_id"`
		Patch           *struct {
			IsBackgrounded *bool  `json:"is_backgrounded"`
			Status         string `json:"status"`
		} `json:"patch"`
	}
	if json.Unmarshal(raw, &f) != nil || f.OwnedBySubagent || f.ParentTaskID != "" {
		return
	}

	t.stateMu.Lock()
	defer t.stateMu.Unlock()
	if t.fgTasks == nil {
		t.fgTasks = make(map[string]*claudeForegroundTask)
	}
	switch subtype {
	case "task_started":
		if f.ToolUseID == "" || f.IsBackgrounded == nil || *f.IsBackgrounded {
			return
		}
		t.fgTasks[f.ToolUseID] = &claudeForegroundTask{
			toolUseID: f.ToolUseID,
			nativeID:  f.TaskID,
			startedAt: time.Now(),
		}
		t.scheduleSteerNudgeLocked()
	case "task_updated":
		if f.Patch == nil {
			return
		}
		moved := f.Patch.IsBackgrounded != nil && *f.Patch.IsBackgrounded
		if moved || f.Patch.Status != "" && f.Patch.Status != "running" && f.Patch.Status != "pending" {
			t.dropForegroundTaskLocked(f.ToolUseID, f.TaskID)
		}
	case "task_notification":
		t.dropForegroundTaskLocked(f.ToolUseID, f.TaskID)
	}
}

// noteForegroundToolResults drops foreground calls whose tool_result reached the main agent.
func (t *claudeActiveTurn) noteForegroundToolResults(rawMessage json.RawMessage) {
	if len(rawMessage) == 0 {
		return
	}
	var msg struct {
		Content []struct {
			Type      string `json:"type"`
			ToolUseID string `json:"tool_use_id"`
		} `json:"content"`
	}
	if json.Unmarshal(rawMessage, &msg) != nil {
		return
	}
	t.stateMu.Lock()
	defer t.stateMu.Unlock()
	for _, b := range msg.Content {
		if b.Type == "tool_result" && b.ToolUseID != "" {
			t.dropForegroundTaskLocked(b.ToolUseID, "")
		}
	}
}

func (t *claudeActiveTurn) dropForegroundTaskLocked(toolUseID, nativeID string) {
	if toolUseID != "" {
		delete(t.fgTasks, toolUseID)
	}
	if nativeID == "" {
		return
	}
	for id, fg := range t.fgTasks {
		if fg.nativeID == nativeID {
			delete(t.fgTasks, id)
		}
	}
}

// clearForegroundTasksLocked: the main agent reached a result, so nothing is in the foreground.
func (t *claudeActiveTurn) clearForegroundTasksLocked() {
	for id := range t.fgTasks {
		delete(t.fgTasks, id)
	}
	if t.steerNudgeTimer != nil {
		t.steerNudgeTimer.Stop()
		t.steerNudgeTimer = nil
	}
}

// waitingSteerSinceLocked is when the oldest person's steer still in Claude's queue was sent.
// Messages from other agents (crew updates, thread messages) wait for the next step as before.
func (t *claudeActiveTurn) waitingSteerSinceLocked() (time.Time, bool) {
	var since time.Time
	for _, st := range t.pendingSteers {
		if !st.fromPerson || st.consumed || st.cancelled || st.completed {
			continue
		}
		if since.IsZero() || st.queuedAt.Before(since) {
			since = st.queuedAt
		}
	}
	return since, !since.IsZero()
}

// foregroundDueAt is when fg should move to the background for a steer waiting since `since`.
func foregroundDueAt(fg *claudeForegroundTask, since time.Time, grace time.Duration) time.Time {
	at := since
	if fg.startedAt.After(at) {
		at = fg.startedAt
	}
	return at.Add(grace)
}

// scheduleSteerNudgeLocked arms the timer for the next foreground call that is due to move.
func (t *claudeActiveTurn) scheduleSteerNudgeLocked() {
	if t.steerNudgeTimer != nil {
		t.steerNudgeTimer.Stop()
		t.steerNudgeTimer = nil
	}
	since, ok := t.waitingSteerSinceLocked()
	if !ok {
		return
	}
	grace := steerNudgeGrace
	var due time.Time
	for _, fg := range t.fgTasks {
		if fg.requested {
			continue
		}
		if at := foregroundDueAt(fg, since, grace); due.IsZero() || at.Before(due) {
			due = at
		}
	}
	if due.IsZero() {
		return
	}
	delay := time.Until(due)
	if delay < 0 {
		delay = 0
	}
	t.steerNudgeTimer = time.AfterFunc(delay, t.runSteerNudge)
}

// runSteerNudge moves every due foreground call to the background. It runs on a timer goroutine:
// the control_response comes back through the stdout reader, which must not block on it.
func (t *claudeActiveTurn) runSteerNudge() {
	if t.cancelled.Load() || t.inputClosed.Load() {
		return
	}
	now := time.Now()
	t.stateMu.Lock()
	t.steerNudgeTimer = nil
	var due []string
	if since, ok := t.waitingSteerSinceLocked(); ok {
		grace := steerNudgeGrace
		for id, fg := range t.fgTasks {
			if !fg.requested && !now.Before(foregroundDueAt(fg, since, grace)) {
				fg.requested = true
				due = append(due, id)
			}
		}
	}
	t.scheduleSteerNudgeLocked()
	t.stateMu.Unlock()

	for _, id := range due {
		// A CLI without background_tasks answers with an error; the steer then waits as before.
		ctx, cancel := context.WithTimeout(t.turnCtx, 5*time.Second)
		_, _ = t.sendControlRequest(ctx, map[string]any{
			"subtype":     "background_tasks",
			"tool_use_id": id,
		})
		cancel()
	}
}
