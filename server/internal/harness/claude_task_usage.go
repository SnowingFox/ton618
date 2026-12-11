// Subagent accounting: live token/tool usage from task_progress (throttled), final usage and the
// native agent id from the Agent tool result / task notifications, and the launch prompt.
package harness

import (
	"encoding/json"
	"strings"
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

// startResumedSubagent handles a system task frame (task_started, task_updated, or
// background_tasks_changed) whose task_id is the native agent id of a stopped subagent that
// the parent resumed with SendMessage. A task of this turn is reopened in place; a task from
// an earlier turn gets a new row linked through ResumedFrom. Returns ("", false) when the
// frame is not a resume.
func (t *claudeActiveTurn) startResumedSubagent(rawTaskID, callID string) (string, bool) {
	if rawTaskID == "" {
		return "", false
	}
	t.stateMu.Lock()
	canon, known := t.taskAliasToCanon[rawTaskID]
	task := t.activeTasks[canon]
	if known && task != nil {
		terminal := task.Status == protocol.BackgroundTaskCompleted || task.Status == protocol.BackgroundTaskError ||
			task.Status == protocol.BackgroundTaskStopped
		// A finished task starting again under its own native id is a resume, whether the id was
		// learned from the Agent result (AgentID) or the row was keyed by it.
		if !terminal {
			t.stateMu.Unlock()
			return "", false
		}
		if task.AgentID == "" {
			task.AgentID = rawTaskID
		}
		msgs, smCallIDs := t.takeSentMessagesLocked(rawTaskID, callID)
		task.Messages = append(task.Messages, msgs...)
		task.Status = protocol.BackgroundTaskRunning
		t.bgTasks[canon] = true
		task.CompletedAt = ""
		task.Interrupted = false
		task.Resumable = false
		task.LiveActivity = "Resuming…"
		if callID != "" {
			t.taskAliasToCanon[callID] = canon
		}
		for _, smID := range smCallIDs {
			if smID != "" {
				t.taskAliasToCanon[smID] = canon
			}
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
		return canon, true
	}
	t.stateMu.Unlock()

	prior := t.cb.lookupTask(rawTaskID, "")
	if prior == nil || (prior.AgentID != rawTaskID && prior.ID != rawTaskID && prior.TaskID != rawTaskID) {
		return "", false
	}
	canonID := t.upsertSystemTaskStart(rawTaskID, callID, protocol.BackgroundTaskSubagent, prior.Title, prior.Role, prior.Model, "", "Resuming…")
	t.stateMu.Lock()
	if task := t.activeTasks[canonID]; task != nil {
		t.bgTasks[canonID] = true
		task.ResumedFrom = prior.ID
		task.AgentID = rawTaskID
		task.SubagentType = prior.SubagentType
		task.Prompt = prior.Prompt
		msgs, smCallIDs := t.takeSentMessagesLocked(rawTaskID, callID)
		task.Messages = append(task.Messages, msgs...)
		t.taskAliasToCanon[rawTaskID] = canonID
		// The resumed agent's frames may name either its original launch call or the
		// SendMessage call that resumed it as parent_tool_use_id.
		for _, id := range append([]string{prior.CallID, prior.ID}, smCallIDs...) {
			if id != "" {
				if _, taken := t.taskAliasToCanon[id]; !taken {
					t.taskAliasToCanon[id] = canonID
				}
			}
		}
	}
	t.stateMu.Unlock()
	t.emitTaskSnapshot(canonID)
	return canonID, true
}

// noteSendMessage records the text of the parent's SendMessage on the subagent it addresses, so
// the subagent pane shows what the main agent told it. A subagent this turn knows gets it now;
// one from an earlier turn gets it when its resumed run starts (startResumedSubagent).
func (t *claudeActiveTurn) noteSendMessage(callID, toolName string, input map[string]any) {
	if callID == "" || !isSendMessageTool(toolName) || len(input) == 0 {
		return
	}
	to, _ := stringField(input, "to", "agentId", "agent_id")
	text, _ := stringField(input, "message", "content")
	to, text = strings.TrimSpace(to), strings.TrimSpace(text)
	if to == "" || text == "" {
		return
	}
	msg := protocol.SubagentMessage{
		ID: "send-" + callID, Direction: "to_subagent", Kind: "send_message", Text: text, TS: nowRFC3339(),
	}
	t.stateMu.Lock()
	if t.sentMessageCalls[callID] {
		t.stateMu.Unlock()
		return
	}
	t.sentMessageCalls[callID] = true
	canon := t.resolveActiveTaskByRefLocked(to)
	task := t.activeTasks[canon]
	if canon == "" || task == nil {
		t.pendingSentMessages = append(t.pendingSentMessages, pendingSentMessage{callID: callID, to: to, msg: msg})
		t.stateMu.Unlock()
		return
	}
	task.Messages = append(task.Messages, msg)
	if _, taken := t.taskAliasToCanon[callID]; !taken {
		t.taskAliasToCanon[callID] = canon
	}
	t.stateMu.Unlock()
	t.emitTaskSnapshot(canon)
}

// noteSendMessageResult links a SendMessage tool_call id to the resumed subagent named in its
// receipt (`resumedAgentId`), flushing any still-pending message that did not match by `to`.
func (t *claudeActiveTurn) noteSendMessageResult(callID, outputText string, toolUseResult json.RawMessage) {
	if callID == "" {
		return
	}
	resumedID := extractResumedAgentID(toolUseResult, outputText)
	if resumedID == "" {
		return
	}
	t.stateMu.Lock()
	canon := t.resolveActiveTaskByRefLocked(resumedID)
	task := t.activeTasks[canon]
	if canon == "" || task == nil {
		t.stateMu.Unlock()
		return
	}
	if task.AgentID == "" {
		task.AgentID = resumedID
	}
	if _, taken := t.taskAliasToCanon[callID]; !taken {
		t.taskAliasToCanon[callID] = canon
	}
	msgs, _ := t.takeSentMessagesLocked(resumedID, callID)
	changed := len(msgs) > 0
	if changed {
		task.Messages = append(task.Messages, msgs...)
	}
	t.stateMu.Unlock()
	if changed {
		t.emitTaskSnapshot(canon)
	}
}

func extractResumedAgentID(toolUseResult json.RawMessage, outputText string) string {
	var parsed struct {
		ResumedAgentID string `json:"resumedAgentId"`
		ResumedSnake   string `json:"resumed_agent_id"`
	}
	if len(toolUseResult) > 0 && json.Unmarshal(toolUseResult, &parsed) == nil {
		if id := firstNonEmpty(parsed.ResumedAgentID, parsed.ResumedSnake); id != "" {
			return id
		}
	}
	if trimmed := strings.TrimSpace(outputText); strings.HasPrefix(trimmed, "{") {
		if json.Unmarshal([]byte(trimmed), &parsed) == nil {
			return firstNonEmpty(parsed.ResumedAgentID, parsed.ResumedSnake)
		}
	}
	return ""
}

// resolveActiveTaskByRefLocked matches an exact task id/alias or a unique >=6-char agentId prefix.
// Caller holds stateMu.
func (t *claudeActiveTurn) resolveActiveTaskByRefLocked(ref string) string {
	if ref == "" {
		return ""
	}
	if canon, ok := t.taskAliasToCanon[ref]; ok {
		if t.activeTasks[canon] != nil {
			return canon
		}
	}
	if t.activeTasks[ref] != nil {
		return ref
	}
	if len(ref) >= 6 {
		for canon, task := range t.activeTasks {
			if task == nil {
				continue
			}
			if (task.AgentID != "" && strings.HasPrefix(task.AgentID, ref)) || strings.HasPrefix(canon, ref) {
				return canon
			}
		}
	}
	return ""
}

// lookupSubagentParent resolves a frame's parent_tool_use_id to an active subagent task of this
// turn. If the id is the original launch call of a subagent resumed from an earlier turn, it
// discovers the link through LookupTask and caches the alias so steps never leak into the main
// transcript.
func (t *claudeActiveTurn) lookupSubagentParent(parentID string) (string, bool) {
	parentID = strings.TrimSpace(parentID)
	if parentID == "" {
		return "", false
	}
	if canon, ok := t.lookupActiveTask(parentID); ok {
		return canon, true
	}
	prior := t.cb.lookupTask(parentID, "")
	if prior == nil {
		return "", false
	}
	for _, cand := range []string{prior.AgentID, prior.ID, prior.TaskID} {
		if cand == "" {
			continue
		}
		if canon, ok := t.lookupActiveTask(cand); ok {
			t.stateMu.Lock()
			t.taskAliasToCanon[parentID] = canon
			t.stateMu.Unlock()
			return canon, true
		}
	}
	return "", false
}

// pendingSentMessage is a SendMessage to a subagent that has not started in this turn yet.
type pendingSentMessage struct {
	callID, to string
	msg        protocol.SubagentMessage
}

// takeSentMessagesLocked removes and returns the pending SendMessage texts (and their call IDs)
// for the subagent with native id agentID (or sent by callID). Caller holds stateMu.
func (t *claudeActiveTurn) takeSentMessagesLocked(agentID, callID string) ([]protocol.SubagentMessage, []string) {
	var out []protocol.SubagentMessage
	var callIDs []string
	kept := t.pendingSentMessages[:0]
	for _, p := range t.pendingSentMessages {
		if (callID != "" && p.callID == callID) || (agentID != "" && strings.HasPrefix(agentID, p.to)) {
			out = append(out, p.msg)
			if p.callID != "" {
				callIDs = append(callIDs, p.callID)
			}
			continue
		}
		kept = append(kept, p)
	}
	t.pendingSentMessages = kept
	return out, callIDs
}
