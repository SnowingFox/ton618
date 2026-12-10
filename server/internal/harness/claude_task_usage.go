// Subagent accounting: live token/tool usage from task_progress (throttled), final usage and the
// native agent id from the Agent tool result / task notifications, and the launch prompt.
package harness

import (
	"encoding/json"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness/claudeevents"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// taskUsageThrottle bounds live usage snapshots to one task_updated per task per interval.
const taskUsageThrottle = time.Second

// applyTaskUsage records usage on a tracked task and emits a task_updated snapshot. Live
// (non-final) updates are throttled per task; final values always go out.
func (t *claudeActiveTurn) applyTaskUsage(canonID string, u claudeevents.Usage, liveActivity string, final bool) {
	tu := u.TurnUsage()
	if tu == nil {
		return
	}
	t.stateMu.Lock()
	task := t.activeTasks[canonID]
	if task == nil {
		t.stateMu.Unlock()
		return
	}
	if task.Usage != nil && !final && tu.TotalTokens < task.Usage.TotalTokens {
		t.stateMu.Unlock()
		return
	}
	task.Usage = tu
	if liveActivity != "" && !final {
		task.LiveActivity = liveActivity
	}
	now := time.Now()
	if !final {
		if last, ok := t.taskUsageEmitAt[canonID]; ok && now.Sub(last) < taskUsageThrottle {
			t.stateMu.Unlock()
			return
		}
	}
	t.taskUsageEmitAt[canonID] = now
	snapshot := cloneBackgroundTask(task)
	snapshot.Steps = nil // usage snapshots never resend the transcript
	t.stateMu.Unlock()

	ev := protocol.StreamEvent{
		Type:    "task_updated",
		TurnID:  t.req.TurnID,
		BlockID: "task-" + canonID,
		TaskID:  canonID,
		CallID:  snapshot.CallID,
		Task:    snapshot,
	}
	if !final {
		ev.LiveActivity = snapshot.LiveActivity
	}
	t.cb.emit(ev)
}

// applyAgentLaunchLocked stores the Agent tool's prompt and subagent_type on the task and
// reports whether anything changed. Caller holds stateMu.
func applyAgentLaunchLocked(task *protocol.BackgroundTask, toolName string, input map[string]any) bool {
	if task == nil || !claudeevents.IsAgentTool(toolName) || len(input) == 0 {
		return false
	}
	launch := claudeevents.ParseAgentToolInput(input)
	changed := false
	if launch.Prompt != "" && task.Prompt == "" {
		task.Prompt = launch.Prompt
		task.Messages = append(task.Messages, protocol.SubagentMessage{
			ID: "prompt-" + task.ID, Direction: "to_subagent", Kind: "prompt", Text: launch.Prompt, TS: nowRFC3339(),
		})
		changed = true
	}
	if launch.SubagentType != "" && task.SubagentType != launch.SubagentType {
		task.SubagentType = launch.SubagentType
		changed = true
	}
	if launch.Model != "" && task.Model != launch.Model {
		task.Model = launch.Model
		changed = true
	}
	return changed
}

// recordAgentResult applies the Agent tool_result: the native agent id (for SendMessage resume)
// and, for a finished synchronous subagent, its final usage.
func (t *claudeActiveTurn) recordAgentResult(canonID string, toolUseResult, content json.RawMessage, outputText string) {
	res, ok := claudeevents.ParseAgentToolResult(toolUseResult, firstNonEmpty(outputText, claudeevents.ContentText(content)))
	if !ok {
		return
	}
	t.stateMu.Lock()
	task := t.activeTasks[canonID]
	if task == nil || task.Kind != protocol.BackgroundTaskSubagent {
		t.stateMu.Unlock()
		return
	}
	changed := false
	if res.AgentID != "" && task.AgentID != res.AgentID {
		task.AgentID = res.AgentID
		t.taskAliasToCanon[res.AgentID] = canonID
		changed = true
	}
	if res.Model != "" && task.Model == "" {
		task.Model = res.Model
		changed = true
	}
	t.stateMu.Unlock()
	if res.Completed() && res.Usage.TurnUsage() != nil {
		t.applyTaskUsage(canonID, res.Usage, "", true)
	} else if changed {
		t.emitTaskSnapshot(canonID)
	}
}

// emitTaskSnapshot sends the task's current metadata (without steps) as a task_updated.
func (t *claudeActiveTurn) emitTaskSnapshot(canonID string) {
	t.stateMu.Lock()
	task := t.activeTasks[canonID]
	if task == nil {
		t.stateMu.Unlock()
		return
	}
	snapshot := cloneBackgroundTask(task)
	snapshot.Steps = nil
	t.stateMu.Unlock()
	t.cb.emit(protocol.StreamEvent{
		Type:    "task_updated",
		TurnID:  t.req.TurnID,
		BlockID: "task-" + canonID,
		TaskID:  canonID,
		CallID:  snapshot.CallID,
		Task:    snapshot,
	})
}

// isPlaceholderActivity reports generic activity lines that a concrete tool line should win over.
func isPlaceholderActivity(s string) bool {
	switch s {
	case "", "Thinking", "Responding", "Working in background…", "Running in background…", "Monitoring…":
		return true
	}
	return len(s) > 6 && s[:6] == "Using "
}

// startResumedSubagent handles a task_started whose task_id is the native agent id of a stopped
// subagent that the parent resumed with SendMessage. A task of this turn is reopened in place; a
// task from an earlier turn gets a new row linked through ResumedFrom. Returns false when the
// frame is not a resume.
func (t *claudeActiveTurn) startResumedSubagent(rawTaskID, callID string) bool {
	if rawTaskID == "" {
		return false
	}
	t.stateMu.Lock()
	canon, known := t.taskAliasToCanon[rawTaskID]
	task := t.activeTasks[canon]
	if known && task != nil {
		terminal := task.Status == protocol.BackgroundTaskCompleted || task.Status == protocol.BackgroundTaskError ||
			task.Status == protocol.BackgroundTaskStopped
		if !terminal || task.AgentID != rawTaskID {
			t.stateMu.Unlock()
			return false
		}
		task.Status = protocol.BackgroundTaskRunning
		task.CompletedAt = ""
		task.Interrupted = false
		task.Resumable = false
		task.LiveActivity = "Resuming…"
		if callID != "" {
			t.taskAliasToCanon[callID] = canon
		}
		snapshot := cloneBackgroundTask(task)
		snapshot.Steps = nil
		t.stateMu.Unlock()
		t.cb.emit(protocol.StreamEvent{
			Type:         "task_updated",
			TurnID:       t.req.TurnID,
			BlockID:      "task-" + canon,
			TaskID:       canon,
			CallID:       snapshot.CallID,
			Status:       string(protocol.BackgroundTaskRunning),
			LiveActivity: snapshot.LiveActivity,
			Task:         snapshot,
		})
		return true
	}
	t.stateMu.Unlock()

	prior := t.cb.lookupTask(rawTaskID, "")
	if prior == nil || prior.AgentID != rawTaskID {
		return false
	}
	canonID := t.upsertSystemTaskStart(rawTaskID, callID, protocol.BackgroundTaskSubagent, prior.Title, prior.Role, prior.Model, "", "Resuming…")
	t.stateMu.Lock()
	if task := t.activeTasks[canonID]; task != nil {
		task.ResumedFrom = prior.ID
		task.AgentID = rawTaskID
		task.SubagentType = prior.SubagentType
		t.taskAliasToCanon[rawTaskID] = canonID
	}
	t.stateMu.Unlock()
	t.emitTaskSnapshot(canonID)
	return true
}
