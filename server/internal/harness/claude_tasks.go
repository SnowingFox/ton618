package harness

import (
	"encoding/json"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

type toolUseResultBG struct {
	isBackgrounded bool
	bgTaskID       string
}

func parseToolUseResultBG(raw json.RawMessage) toolUseResultBG {
	if len(raw) == 0 {
		return toolUseResultBG{}
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return toolUseResultBG{}
	}
	return inspectBGMap(m)
}

func inspectBGMap(m map[string]any) toolUseResultBG {
	bgID := firstStringField(m, "backgroundTaskId", "background_task_id", "task_id", "taskId", "shell_id", "shellId", "agentId", "agent_id")
	status := strings.ToLower(firstStringField(m, "status"))
	isBG := boolField(m, "is_backgrounded", "isBackgrounded", "isAsync", "is_async", "backgrounded") ||
		status == "async_launched" || status == "backgrounded" || status == "running"
	return toolUseResultBG{
		isBackgrounded: isBG,
		bgTaskID:       bgID,
	}
}

func (t *claudeActiveTurn) lookupActiveTask(id string) (string, bool) {
	id = strings.TrimSpace(id)
	if id == "" {
		return "", false
	}
	t.stateMu.Lock()
	defer t.stateMu.Unlock()
	if canon, ok := t.taskAliasToCanon[id]; ok {
		if _, exists := t.activeTasks[canon]; exists {
			return canon, true
		}
	}
	if _, exists := t.activeTasks[id]; exists {
		return id, true
	}
	return "", false
}

func (t *claudeActiveTurn) ensureTaskFromTool(callID, toolName string, input map[string]any) {
	t.ensureTaskFromToolWithParent(callID, toolName, input, "")
}

// ensureTaskFromToolWithParent creates or enriches the task for a task-launching tool call.
// parentTaskID is set for a subagent launched by another subagent (a nested child task).
func (t *claudeActiveTurn) ensureTaskFromToolWithParent(callID, toolName string, input map[string]any, parentTaskID string) {
	info := extractTaskToolInfo(toolName, input)
	if !info.IsTask {
		return
	}

	now := nowRFC3339()
	t.stateMu.Lock()
	existing, exists := t.activeTasks[callID]
	if !exists {
		task := &protocol.BackgroundTask{
			ID:       callID,
			TaskID:   callID,
			ThreadID: t.req.ThreadID,
			TurnID:   t.req.TurnID,
			CallID:   callID,
			Kind:     info.Kind,
			Title:    info.Title,
			Role:     info.Role,
			Model: firstNonEmpty(info.Model, func() string {
				if info.Kind == protocol.BackgroundTaskSubagent {
					return t.req.Model
				}
				return ""
			}()),
			Harness:      protocol.HarnessClaudeCode,
			Status:       protocol.BackgroundTaskRunning,
			LiveActivity: info.LiveActivity,
			Command:      info.Command,
			ParentTaskID: parentTaskID,
			StartedAt:    now,
		}
		applyAgentLaunchLocked(task, toolName, input)
		t.activeTasks[callID] = task
		if info.Kind == protocol.BackgroundTaskMonitor || boolField(input, "run_in_background", "runInBackground") {
			t.bgTasks[callID] = true
		}
		t.taskAliasToCanon[callID] = callID
		snapshot := cloneBackgroundTask(task)
		t.stateMu.Unlock()

		t.cb.emit(protocol.StreamEvent{
			Type:         "task_started",
			TurnID:       t.req.TurnID,
			BlockID:      "task-" + callID,
			TaskID:       callID,
			CallID:       callID,
			Kind:         snapshot.Kind,
			Title:        snapshot.Title,
			Role:         snapshot.Role,
			Model:        snapshot.Model,
			Command:      snapshot.Command,
			Task:         snapshot,
			LiveActivity: snapshot.LiveActivity,
			StartedAt:    now,
		})
		return
	}

	changed := false
	if info.Title != "" && (existing.Title == "" || isGenericTaskTitle(existing.Title)) && existing.Title != info.Title {
		existing.Title = info.Title
		changed = true
	}
	if info.Role != "" && existing.Role == "" {
		existing.Role = info.Role
		changed = true
	}
	if info.Model != "" && existing.Model != info.Model {
		existing.Model = info.Model
		changed = true
	}
	if info.Command != "" && existing.Command == "" {
		existing.Command = info.Command
		changed = true
	}
	if info.Kind != "" && existing.Kind == "" {
		existing.Kind = info.Kind
		changed = true
	}
	if info.Kind == protocol.BackgroundTaskMonitor || boolField(input, "run_in_background", "runInBackground") {
		t.bgTasks[callID] = true
	}
	if applyAgentLaunchLocked(existing, toolName, input) {
		changed = true
	}
	if parentTaskID != "" && existing.ParentTaskID == "" && parentTaskID != callID {
		existing.ParentTaskID = parentTaskID
		changed = true
	}
	var snapshot *protocol.BackgroundTask
	if changed {
		snapshot = cloneBackgroundTask(existing)
		snapshot.Steps = nil
	}
	t.stateMu.Unlock()

	if changed && snapshot != nil {
		t.cb.emit(protocol.StreamEvent{
			Type:         "task_updated",
			TurnID:       t.req.TurnID,
			BlockID:      "task-" + callID,
			TaskID:       callID,
			CallID:       callID,
			Kind:         snapshot.Kind,
			Title:        snapshot.Title,
			Role:         snapshot.Role,
			Model:        snapshot.Model,
			Command:      snapshot.Command,
			Task:         snapshot,
			LiveActivity: snapshot.LiveActivity,
		})
	}
}

func isGenericTaskTitle(title string) bool {
	switch strings.TrimSpace(title) {
	case "", "Subagent", "Monitor", "Background Shell", "Background Task", "Agent", "Task":
		return true
	default:
		return false
	}
}

func (t *claudeActiveTurn) handleTaskToolResult(
	taskID, callID string,
	isError bool,
	outputText string,
	rawContent json.RawMessage,
	bgMeta toolUseResultBG,
	toolUseResult json.RawMessage,
) {
	if !isError {
		t.recordAgentResult(taskID, toolUseResult, rawContent, outputText)
	}
	// Check raw content JSON for background indicators too.
	contentBG := parseToolUseResultBG(rawContent)
	stillBG := bgMeta.isBackgrounded || contentBG.isBackgrounded
	bgTaskID := firstNonEmpty(bgMeta.bgTaskID, contentBG.bgTaskID)

	t.stateMu.Lock()
	task := t.activeTasks[taskID]
	taskKind := protocol.BackgroundTaskSubagent
	if task != nil {
		taskKind = task.Kind
	}
	if !isError {
		textBG, textID := parseBackgroundTaskOutputHint(taskKind, outputText)
		if textBG {
			stillBG = true
		}
		if bgTaskID == "" && textID != "" {
			bgTaskID = textID
		}
	}

	var orphanToClose string
	if stillBG && !isError {
		t.bgTasks[taskID] = true
		if bgTaskID != "" {
			orphanToClose = t.bindNativeTaskAliasLocked(bgTaskID, taskID)
		}
		liveAct := "Running in background…"
		if taskKind == protocol.BackgroundTaskMonitor {
			liveAct = "Monitoring…"
		} else if taskKind == protocol.BackgroundTaskSubagent {
			liveAct = "Working in background…"
		}
		if task != nil {
			task.Status = protocol.BackgroundTaskRunning
			task.LiveActivity = liveAct
		}
		t.stateMu.Unlock()

		if orphanToClose != "" {
			t.emitOrphanTaskClosed(orphanToClose, callID)
		}

		t.cb.emit(protocol.StreamEvent{
			Type:         "task_updated",
			TurnID:       t.req.TurnID,
			BlockID:      "task-" + taskID,
			TaskID:       taskID,
			CallID:       callID,
			Status:       string(protocol.BackgroundTaskRunning),
			LiveActivity: liveAct,
			OutputDelta:  outputText,
		})
		return
	}

	finalStatus := protocol.BackgroundTaskCompleted
	errText := ""
	summaryText := summarizeTaskOutput(outputText)
	if isError {
		// When the user stopped/interrupted the turn, Claude aborts in-flight foreground
		// Agent calls with a synthetic "The user doesn't want to proceed with this tool use"
		// error. Treat that as a clean stop rather than turning the card red with an error.
		interruptedAbort := t.cancelled.Load() || t.mainInterrupted.Load() || isUserInterruptedToolError(outputText)
		if interruptedAbort {
			alreadyStopped := task != nil && task.Status == protocol.BackgroundTaskStopped
			finalStatus = protocol.BackgroundTaskStopped
			summaryText = ""
			if alreadyStopped {
				t.stateMu.Unlock()
				return
			}
		} else {
			finalStatus = protocol.BackgroundTaskError
			errText = outputText
		}
	}
	completedAt := nowRFC3339()
	if task != nil {
		task.Status = finalStatus
		task.LiveActivity = ""
		task.CompletedAt = completedAt
	}
	t.stateMu.Unlock()

	t.cb.emit(protocol.StreamEvent{
		Type:    "task_completed",
		TurnID:  t.req.TurnID,
		BlockID: "task-" + taskID,
		TaskID:  taskID,
		CallID:  callID,
		Status:  string(finalStatus),
		Summary: summaryText,
		Output: func() string {
			if finalStatus == protocol.BackgroundTaskStopped && isError {
				return ""
			}
			return outputText
		}(),
		Error:       errText,
		CompletedAt: completedAt,
	})
}

func isUserInterruptedToolError(outputText string) bool {
	low := strings.ToLower(strings.TrimSpace(outputText))
	if low == "" {
		return false
	}
	return strings.Contains(low, "the user doesn't want to proceed with this tool use") ||
		strings.Contains(low, "request interrupted by user") ||
		strings.Contains(low, "interrupted by the user")
}

func parseBackgroundTaskOutputHint(kind protocol.BackgroundTaskKind, outputText string) (bool, string) {
	if strings.TrimSpace(outputText) == "" {
		return false, ""
	}
	low := strings.ToLower(outputText)
	switch kind {
	case protocol.BackgroundTaskMonitor:
		if strings.Contains(low, "monitor started") || strings.Contains(low, "running in background") || strings.Contains(low, "is_backgrounded") {
			return true, extractPrefixedToken(outputText, "(task ")
		}
	case protocol.BackgroundTaskShell:
		if strings.Contains(low, "running in background") || strings.Contains(low, "is_backgrounded") {
			return true, extractPrefixedToken(outputText, "with id:")
		}
	case protocol.BackgroundTaskSubagent:
		if strings.Contains(low, "async agent launched") {
			return true, extractPrefixedToken(outputText, "agentid:")
		}
	}
	return false, ""
}

// handleAuxiliaryTaskToolResult observes BashOutput, TaskOutput, KillShell, and TaskStop tool_results
// so tracked background tasks update their output or finalize promptly when polled or stopped.
func (t *claudeActiveTurn) handleAuxiliaryTaskToolResult(toolName string, input map[string]any, outputText string) {
	lower := strings.ToLower(strings.TrimSpace(toolName))
	if input == nil {
		return
	}
	targetID := firstStringField(input, "shell_id", "shellId", "bash_id", "bashId", "task_id", "taskId", "id")
	if targetID == "" {
		return
	}
	canonID, ok := t.lookupActiveTask(targetID)
	if !ok {
		return
	}

	switch lower {
	case "killshell", "kill_shell", "taskstop", "task_stop":
		completedAt := nowRFC3339()
		t.stateMu.Lock()
		task := t.activeTasks[canonID]
		if task == nil || (task.Status != protocol.BackgroundTaskRunning && task.Status != protocol.BackgroundTaskWaiting) {
			t.stateMu.Unlock()
			return
		}
		task.Status = protocol.BackgroundTaskStopped
		task.LiveActivity = ""
		task.CompletedAt = completedAt
		callID := task.CallID
		t.stateMu.Unlock()

		t.cb.emit(protocol.StreamEvent{
			Type:        "task_completed",
			TurnID:      t.req.TurnID,
			BlockID:     "task-" + canonID,
			TaskID:      canonID,
			CallID:      callID,
			Status:      string(protocol.BackgroundTaskStopped),
			Summary:     firstNonEmpty(summarizeTaskOutput(outputText), "Stopped"),
			Output:      outputText,
			CompletedAt: completedAt,
		})

	case "bashoutput", "bash_output", "taskoutput", "task_output":
		lowOut := strings.ToLower(outputText)
		if strings.Contains(lowOut, "status: completed") || strings.Contains(lowOut, "<status>completed</status>") ||
			strings.Contains(lowOut, "exited with code") || strings.Contains(lowOut, "status: failed") ||
			strings.Contains(lowOut, "<status>failed</status>") || strings.Contains(lowOut, "status: killed") ||
			strings.Contains(lowOut, "status: stopped") {
			finalStatus := protocol.BackgroundTaskCompleted
			if strings.Contains(lowOut, "status: failed") || strings.Contains(lowOut, "<status>failed</status>") {
				finalStatus = protocol.BackgroundTaskError
			} else if strings.Contains(lowOut, "status: killed") || strings.Contains(lowOut, "status: stopped") {
				finalStatus = protocol.BackgroundTaskStopped
			}
			completedAt := nowRFC3339()
			t.stateMu.Lock()
			task := t.activeTasks[canonID]
			if task == nil || (task.Status != protocol.BackgroundTaskRunning && task.Status != protocol.BackgroundTaskWaiting) {
				t.stateMu.Unlock()
				return
			}
			task.Status = finalStatus
			task.LiveActivity = ""
			task.CompletedAt = completedAt
			callID := task.CallID
			t.stateMu.Unlock()

			t.cb.emit(protocol.StreamEvent{
				Type:        "task_completed",
				TurnID:      t.req.TurnID,
				BlockID:     "task-" + canonID,
				TaskID:      canonID,
				CallID:      callID,
				Status:      string(finalStatus),
				Summary:     summarizeTaskOutput(outputText),
				Output:      outputText,
				CompletedAt: completedAt,
			})
		} else if strings.TrimSpace(outputText) != "" {
			t.cb.emit(protocol.StreamEvent{
				Type:        "task_updated",
				TurnID:      t.req.TurnID,
				BlockID:     "task-" + canonID,
				TaskID:      canonID,
				OutputDelta: outputText,
			})
		}
	}
}

func extractPrefixedToken(text, prefix string) string {
	lowText := strings.ToLower(text)
	lowPrefix := strings.ToLower(prefix)
	idx := strings.Index(lowText, lowPrefix)
	if idx < 0 {
		return ""
	}
	rest := strings.TrimSpace(text[idx+len(prefix):])
	if rest == "" {
		return ""
	}
	end := strings.IndexFunc(rest, func(r rune) bool {
		return !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-')
	})
	if end >= 0 {
		rest = rest[:end]
	}
	return strings.TrimSpace(rest)
}
