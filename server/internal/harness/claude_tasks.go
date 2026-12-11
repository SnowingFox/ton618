package harness

import (
	"encoding/json"
	"strings"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/harness/claudeevents"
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
			ID:           callID,
			TaskID:       callID,
			ThreadID:     t.req.ThreadID,
			TurnID:       t.req.TurnID,
			CallID:       callID,
			Kind:         info.Kind,
			Title:        info.Title,
			Role:         info.Role,
			Model:        firstNonEmpty(info.Model, func() string { if info.Kind == protocol.BackgroundTaskSubagent { return t.req.Model }; return "" }()),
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
		Type:        "task_completed",
		TurnID:      t.req.TurnID,
		BlockID:     "task-" + taskID,
		TaskID:      taskID,
		CallID:      callID,
		Status:      string(finalStatus),
		Summary:     summaryText,
		Output:      func() string { if finalStatus == protocol.BackgroundTaskStopped && isError { return "" }; return outputText }(),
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

// --- Native Claude Code `type: "system"` task lifecycle frames ---

// nestedTaskOwner returns the task id of the subagent that owns a system task frame when the
// frame describes work launched inside a subagent (a Bash/Monitor call the subagent made, or a
// task whose parent_task_id is a subagent). Such frames must never become top-level rows.
// owned is true when the frame belongs to some subagent even if the owner is not tracked here.
func (t *claudeActiveTurn) nestedTaskOwner(ev claudeevents.SystemTaskEvent, envelopeParent string) (ownerID string, owned bool) {
	t.stateMu.Lock()
	defer t.stateMu.Unlock()
	// A frame for a task this turn already tracks as its own row is not nested.
	for _, id := range []string{ev.ToolUseID, ev.TaskID} {
		if id == "" {
			continue
		}
		if canon, ok := t.taskAliasToCanon[id]; ok && t.activeTasks[canon] != nil {
			return "", false
		}
	}
	// Tool calls seen in a subagent stream, and nested tasks classified earlier (later frames
	// such as task_notification no longer carry parent_task_id).
	for _, id := range []string{ev.ToolUseID, ev.TaskID} {
		if owner, ok := t.subToolOwner[id]; ok && id != "" {
			return owner, true
		}
	}
	owner, owned := "", false
	for _, parent := range []string{envelopeParent, ev.ParentTaskID} {
		if parent == "" {
			continue
		}
		owned = true
		if canon, ok := t.taskAliasToCanon[parent]; ok {
			owner = canon
			break
		}
		if _, ok := t.activeTasks[parent]; ok {
			owner = parent
			break
		}
	}
	if !owned && !ev.OwnedBySubagent {
		return "", false
	}
	for _, id := range []string{ev.ToolUseID, ev.TaskID} {
		if id != "" {
			t.subToolOwner[id] = owner
		}
	}
	return owner, true
}

func (t *claudeActiveTurn) handleSystemTaskEvent(subtype string, rawLine []byte, envelopeParent string) {
	if ev, ok := claudeevents.ParseSystemTaskEvent(rawLine); ok {
		if owner, owned := t.nestedTaskOwner(ev, envelopeParent); owned {
			// Work inside a subagent: its tool call already appears as a step of the owning
			// task (via the subagent stream); only refresh the owner's activity.
			if owner != "" && ev.Subtype == "task_started" && ev.Description != "" {
				t.emitSubagentUpdate(owner, truncateString(ev.Description, 80), nil)
			}
			return
		}
	}
	var frame struct {
		TaskID          string          `json:"task_id"`
		TaskIDCamel     string          `json:"taskId"`
		ID              string          `json:"id"`
		ToolUseID       string          `json:"tool_use_id"`
		ToolUseIDCamel  string          `json:"toolUseId"`
		CallID          string          `json:"call_id"`
		CallIDCamel     string          `json:"callId"`
		TaskType        string          `json:"task_type"`
		TaskTypeCamel   string          `json:"taskType"`
		Kind            string          `json:"kind"`
		Description     string          `json:"description"`
		Title           string          `json:"title"`
		Name            string          `json:"name"`
		Role            string          `json:"role"`
		SubagentType    string          `json:"subagent_type"`
		AgentType       string          `json:"agent_type"`
		Model           string          `json:"model"`
		Command         string          `json:"command"`
		Status          string          `json:"status"`
		IsError         bool            `json:"is_error"`
		IsBackgrounded  *bool           `json:"is_backgrounded"`
		Summary         string          `json:"summary"`
		Output          string          `json:"output"`
		OutputDelta     string          `json:"output_delta"`
		OutputDeltaCml  string          `json:"outputDelta"`
		Delta           string          `json:"delta"`
		Result          string          `json:"result"`
		Message         string          `json:"message"`
		LastToolName    string          `json:"last_tool_name"`
		LastToolNameCml string          `json:"lastToolName"`
		LiveActivity    string          `json:"live_activity"`
		LiveActivityCml string          `json:"liveActivity"`
		CurrentActivity string          `json:"current_activity"`
		Activity        string          `json:"activity"`
		Progress        json.RawMessage `json:"progress"`
		Patch           *struct {
			Status      string `json:"status"`
			Description string `json:"description"`
			Summary     string `json:"summary"`
			Activity    string `json:"activity"`
			Output      string `json:"output"`
			Error       string `json:"error"`
			EndTime     *int64 `json:"end_time"`
		} `json:"patch"`
		Tasks []struct {
			TaskID      string `json:"task_id"`
			ID          string `json:"id"`
			ToolUseID   string `json:"tool_use_id"`
			TaskType    string `json:"task_type"`
			Kind        string `json:"kind"`
			Description string `json:"description"`
			Title       string `json:"title"`
			Command     string `json:"command"`
			Status      string `json:"status"`
			Summary     string `json:"summary"`
			Output      string `json:"output"`
			Activity    string `json:"activity"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal(rawLine, &frame); err != nil {
		return
	}

	rawTaskID := firstNonEmpty(frame.TaskID, frame.TaskIDCamel, frame.ID)
	callID := firstNonEmpty(frame.ToolUseID, frame.ToolUseIDCamel, frame.CallID, frame.CallIDCamel)
	var sysUsage claudeevents.Usage
	if ev, ok := claudeevents.ParseSystemTaskEvent(rawLine); ok && ev.HasUsage {
		sysUsage = ev.Usage
	}
	kind := mapSystemTaskKind(firstNonEmpty(frame.TaskType, frame.TaskTypeCamel, frame.Kind))
	title := firstNonEmpty(frame.Description, frame.Title, frame.Name)
	role := firstNonEmpty(frame.SubagentType, frame.Role, frame.AgentType)
	liveAct := extractProgressActivity(
		firstNonEmpty(frame.LiveActivity, frame.LiveActivityCml, frame.CurrentActivity, frame.Activity),
		firstNonEmpty(frame.LastToolName, frame.LastToolNameCml),
		frame.Progress,
	)

	switch subtype {
	case "task_started":
		// Skip foreground local_bash task_started frames (normal Bash calls that already have a tool_call block).
		if kind == protocol.BackgroundTaskShell && frame.IsBackgrounded != nil && !*frame.IsBackgrounded {
			if _, exists := t.lookupActiveTask(callID); !exists {
				return
			}
		}
		if kind == protocol.BackgroundTaskSubagent {
			if _, ok := t.startResumedSubagent(rawTaskID, callID); ok {
				return
			}
		}
		t.upsertSystemTaskStart(rawTaskID, callID, kind, title, role, frame.Model, frame.Command, liveAct)

	case "task_updated", "task_progress":
		rawStatus := frame.Status
		summary := frame.Summary
		outDelta := firstNonEmptyPreserveWhitespace(frame.OutputDelta, frame.OutputDeltaCml, frame.Delta, frame.Output)
		errText := ""
		if frame.Patch != nil {
			if rawStatus == "" {
				rawStatus = frame.Patch.Status
			}
			if title == "" {
				title = frame.Patch.Description
			}
			if summary == "" {
				summary = frame.Patch.Summary
			}
			if liveAct == "" {
				liveAct = frame.Patch.Activity
			}
			if outDelta == "" {
				outDelta = frame.Patch.Output
			}
			if frame.Patch.Error != "" {
				errText = frame.Patch.Error
			}
		}
		mappedStatus := mapBackgroundTaskStatus(rawStatus, frame.IsError || errText != "")
		isTerminal := mappedStatus == protocol.BackgroundTaskCompleted || mappedStatus == protocol.BackgroundTaskError || mappedStatus == protocol.BackgroundTaskStopped

		// Avoid spawning a brand-new task block for a terminal task_updated of an untracked foreground Bash call.
		canonID, exists := t.lookupActiveTask(rawTaskID)
		if !exists && callID != "" {
			canonID, exists = t.lookupActiveTask(callID)
		}
		if !exists {
			if isTerminal {
				return
			}
			if kind == protocol.BackgroundTaskSubagent {
				if id, ok := t.startResumedSubagent(rawTaskID, callID); ok {
					canonID = id
					exists = true
				}
			}
			if !exists {
				canonID = t.upsertSystemTaskStart(rawTaskID, callID, kind, title, role, frame.Model, frame.Command, liveAct)
			}
		}

		if isTerminal {
			completedAt := nowRFC3339()
			t.stateMu.Lock()
			task := t.activeTasks[canonID]
			if task != nil && (task.Status == protocol.BackgroundTaskCompleted || task.Status == protocol.BackgroundTaskError || task.Status == protocol.BackgroundTaskStopped) {
				t.stateMu.Unlock()
				return
			}
			if task != nil {
				task.Status = mappedStatus
				task.LiveActivity = ""
				task.CompletedAt = completedAt
				if summary != "" {
					task.Summary = summary
				}
			}
			resolvedCallID := callID
			if resolvedCallID == "" && task != nil {
				resolvedCallID = task.CallID
			}
			t.stateMu.Unlock()

			t.cb.emit(protocol.StreamEvent{
				Type:        "task_completed",
				TurnID:      t.req.TurnID,
				BlockID:     "task-" + canonID,
				TaskID:      canonID,
				CallID:      resolvedCallID,
				Status:      string(mappedStatus),
				Summary:     firstNonEmpty(summary, summarizeTaskOutput(outDelta)),
				Output:      outDelta,
				Error:       errText,
				CompletedAt: completedAt,
			})
			return
		}

		if liveAct == "" && title != "" {
			liveAct = title
		}

		t.stateMu.Lock()
		if task, ok := t.activeTasks[canonID]; ok {
			// A generic progress line ("Using Read", the task description) never replaces a
			// concrete one from the subagent stream ("Read: coordinator.go").
			if task.Kind == protocol.BackgroundTaskSubagent && !isPlaceholderActivity(task.LiveActivity) &&
				(isPlaceholderActivity(liveAct) || liveAct == task.Title) {
				liveAct = task.LiveActivity
			}
			// Between steps, progress frames still name the tool that just finished
			// ("Using Bash") or only the description; neither is what the subagent is doing.
			if task.Kind == protocol.BackgroundTaskSubagent && task.LiveActivity == subagentBetweenStepsActivity &&
				(isPlaceholderActivity(liveAct) || liveAct == task.Title) {
				liveAct = task.LiveActivity
			}
			if liveAct != "" {
				task.LiveActivity = liveAct
			}
			if mappedStatus != "" {
				task.Status = mappedStatus
			}
			if summary != "" {
				task.Summary = summary
			}
		}
		t.stateMu.Unlock()

		if sysUsage.TurnUsage() != nil {
			t.applyTaskUsage(canonID, sysUsage, liveAct, false)
			if mappedStatus == "" && summary == "" && outDelta == "" {
				return
			}
		}
		t.cb.emit(protocol.StreamEvent{
			Type:         "task_updated",
			TurnID:       t.req.TurnID,
			BlockID:      "task-" + canonID,
			TaskID:       canonID,
			CallID:       callID,
			Status:       string(mappedStatus),
			LiveActivity: liveAct,
			Summary:      summary,
			OutputDelta:  outDelta,
		})

	case "task_notification":
		// If this notification belongs to an untracked foreground Bash tool call, do not spawn a ghost task block.
		canonID, exists := t.lookupActiveTask(rawTaskID)
		if !exists && callID != "" {
			canonID, exists = t.lookupActiveTask(callID)
		}
		if !exists {
			t.stateMu.Lock()
			wasEmittedAsRegularTool := callID != "" && t.emittedToolCalls[callID]
			t.stateMu.Unlock()
			if wasEmittedAsRegularTool {
				return
			}
			// A subagent of an earlier turn (the restart replay "didn't finish before the previous
			// session ended"): update its row instead of adding a bare "Subagent" one.
			if kind == protocol.BackgroundTaskSubagent && rawTaskID != "" && t.cb.lookupTask(rawTaskID, title) != nil {
				t.applyTaskNotification(claudeevents.TaskNotification{
					TaskIDs:   []string{rawTaskID},
					ToolUseID: callID,
					Status:    frame.Status,
					Summary:   frame.Summary,
					Result:    firstNonEmptyPreserveWhitespace(frame.Output, frame.Result, frame.Message),
					Usage:     sysUsage,
				}, rawTaskID, callID)
				return
			}
			canonID = t.upsertSystemTaskStart(rawTaskID, callID, kind, title, role, frame.Model, frame.Command, "")
		}
		finalStatus := mapBackgroundTaskStatus(frame.Status, frame.IsError)
		if finalStatus == "" || finalStatus == protocol.BackgroundTaskRunning || finalStatus == protocol.BackgroundTaskWaiting {
			finalStatus = protocol.BackgroundTaskCompleted
		}
		output := firstNonEmptyPreserveWhitespace(frame.Output, frame.Result, frame.Message)
		summary := firstNonEmpty(frame.Summary, summarizeTaskOutput(output))
		errText := ""
		if finalStatus == protocol.BackgroundTaskError {
			errText = firstNonEmpty(summary, output, "Task failed")
		}
		completedAt := nowRFC3339()

		t.stateMu.Lock()
		task := t.activeTasks[canonID]
		alreadyTerminal := task != nil && (task.Status == protocol.BackgroundTaskCompleted || task.Status == protocol.BackgroundTaskError || task.Status == protocol.BackgroundTaskStopped)
		var notifSnapshot *protocol.BackgroundTask
		if task != nil {
			if tu := sysUsage.TurnUsage(); tu != nil {
				task.Usage = tu
			}
			task.Status = finalStatus
			task.LiveActivity = ""
			if task.CompletedAt == "" {
				task.CompletedAt = completedAt
			}
			if summary != "" {
				task.Summary = summary
			}
		}
		resolvedCallID := callID
		if resolvedCallID == "" && task != nil {
			resolvedCallID = task.CallID
		}
		if task != nil && task.Usage != nil {
			notifSnapshot = cloneBackgroundTask(task)
			notifSnapshot.Steps = nil
		}
		t.scheduleCloseIfIdleLocked()
		t.stateMu.Unlock()

		// Even if task_updated already marked it terminal, emit task_completed if we have richer summary/output.
		if alreadyTerminal && summary == "" && output == "" && notifSnapshot == nil {
			return
		}

		t.cb.emit(protocol.StreamEvent{
			Type:        "task_completed",
			TurnID:      t.req.TurnID,
			BlockID:     "task-" + canonID,
			TaskID:      canonID,
			CallID:      resolvedCallID,
			Status:      string(finalStatus),
			Summary:     summary,
			Output:      output,
			Error:       errText,
			CompletedAt: completedAt,
			Task:        notifSnapshot,
		})

	case "background_tasks_changed":
		presentCanon := make(map[string]bool, len(frame.Tasks))
		for _, item := range frame.Tasks {
			tid := firstNonEmpty(item.TaskID, item.ID)
			cid := item.ToolUseID
			if tid == "" && cid == "" {
				continue
			}
			k := mapSystemTaskKind(firstNonEmpty(item.TaskType, item.Kind))
			itemTitle := firstNonEmpty(item.Description, item.Title)
			st := mapBackgroundTaskStatus(item.Status, false)

			var canonID string
			var exists bool
			for _, cand := range []string{cid, tid} {
				if cand == "" {
					continue
				}
				if id, ok := t.lookupActiveTask(cand); ok {
					canonID = id
					exists = true
					break
				}
			}
			if !exists {
				itemTerminal := st == protocol.BackgroundTaskCompleted || st == protocol.BackgroundTaskError || st == protocol.BackgroundTaskStopped
				if k == protocol.BackgroundTaskSubagent && tid != "" {
					if itemTerminal && t.cb.lookupTask(tid, itemTitle) != nil {
						t.applyTaskNotification(claudeevents.TaskNotification{
							TaskIDs:   []string{tid},
							ToolUseID: cid,
							Status:    item.Status,
							Summary:   firstNonEmpty(item.Summary, summarizeTaskOutput(item.Output)),
							Result:    item.Output,
						}, tid, cid)
						continue
					}
					if !itemTerminal {
						if id, ok := t.startResumedSubagent(tid, cid); ok {
							presentCanon[id] = true
							continue
						}
					}
				}
				canonID = t.upsertSystemTaskStart(tid, cid, k, itemTitle, "", "", item.Command, item.Activity)
				presentCanon[canonID] = true
				if itemTerminal {
					t.stateMu.Lock()
					if task, ok := t.activeTasks[canonID]; ok {
						task.Status = st
						task.LiveActivity = ""
						task.CompletedAt = nowRFC3339()
					}
					t.stateMu.Unlock()
					t.cb.emit(protocol.StreamEvent{
						Type:        "task_completed",
						TurnID:      t.req.TurnID,
						BlockID:     "task-" + canonID,
						TaskID:      canonID,
						CallID:      cid,
						Status:      string(st),
						Summary:     firstNonEmpty(item.Summary, summarizeTaskOutput(item.Output)),
						Output:      item.Output,
						CompletedAt: nowRFC3339(),
					})
				}
				continue
			}
			presentCanon[canonID] = true

			t.stateMu.Lock()
			var orphanToClose string
			if tid != "" {
				orphanToClose = t.bindNativeTaskAliasLocked(tid, canonID)
			}
			if cid != "" {
				t.taskAliasToCanon[cid] = canonID
			}
			prev := t.activeTasks[canonID]
			prevStatus := protocol.BackgroundTaskRunning
			if prev != nil {
				prevStatus = prev.Status
				if st != "" {
					prev.Status = st
				}
				if item.Activity != "" {
					prev.LiveActivity = item.Activity
				}
			}
			t.stateMu.Unlock()

			if orphanToClose != "" {
				t.emitOrphanTaskClosed(orphanToClose, cid)
			}

			if st != "" && st != prevStatus && (st == protocol.BackgroundTaskCompleted || st == protocol.BackgroundTaskError || st == protocol.BackgroundTaskStopped) {
				t.cb.emit(protocol.StreamEvent{
					Type:        "task_completed",
					TurnID:      t.req.TurnID,
					BlockID:     "task-" + canonID,
					TaskID:      canonID,
					CallID:      cid,
					Status:      string(st),
					Summary:     firstNonEmpty(item.Summary, summarizeTaskOutput(item.Output)),
					Output:      item.Output,
					CompletedAt: nowRFC3339(),
				})
			} else if st != prevStatus || item.Activity != "" {
				t.cb.emit(protocol.StreamEvent{
					Type:         "task_updated",
					TurnID:       t.req.TurnID,
					BlockID:      "task-" + canonID,
					TaskID:       canonID,
					CallID:       cid,
					Status:       string(st),
					LiveActivity: item.Activity,
					Summary:      item.Summary,
				})
			}
		}

		// Any background shell/monitor task previously bound to a native Claude task_id
		// that disappeared from background_tasks_changed has already exited.
		var vanished []struct{ canonID, callID string }
		completedAt := nowRFC3339()
		t.stateMu.Lock()
		for canonID, task := range t.activeTasks {
			if task == nil || presentCanon[canonID] {
				continue
			}
			if task.Status != protocol.BackgroundTaskRunning && task.Status != protocol.BackgroundTaskWaiting {
				continue
			}
			if task.Kind != protocol.BackgroundTaskShell && task.Kind != protocol.BackgroundTaskMonitor {
				continue
			}
			if t.canonToNativeTask[canonID] == "" {
				continue
			}
			task.Status = protocol.BackgroundTaskCompleted
			task.LiveActivity = ""
			task.CompletedAt = completedAt
			vanished = append(vanished, struct{ canonID, callID string }{canonID: canonID, callID: task.CallID})
		}
		t.scheduleCloseIfIdleLocked()
		t.stateMu.Unlock()
		for _, v := range vanished {
			t.cb.emit(protocol.StreamEvent{
				Type:        "task_completed",
				TurnID:      t.req.TurnID,
				BlockID:     "task-" + v.canonID,
				TaskID:      v.canonID,
				CallID:      v.callID,
				Status:      string(protocol.BackgroundTaskCompleted),
				CompletedAt: completedAt,
			})
		}
	}
}

// bindNativeTaskAliasLocked aliases rawTaskID -> canonID and, if a duplicate native-ID task entry
// was previously created before the tool_use_id link arrived, merges and removes the duplicate.
// Returns the orphaned task ID if an active duplicate block must be closed via emitOrphanTaskClosed.
func (t *claudeActiveTurn) bindNativeTaskAliasLocked(rawTaskID, canonID string) string {
	if rawTaskID == "" || canonID == "" {
		return ""
	}
	t.taskAliasToCanon[rawTaskID] = canonID
	t.canonToNativeTask[canonID] = rawTaskID
	if rawTaskID == canonID {
		return ""
	}
	orphan, exists := t.activeTasks[rawTaskID]
	if !exists {
		return ""
	}
	if canon, ok := t.activeTasks[canonID]; ok && canon != nil && orphan != nil {
		if canon.Title == "" || isGenericTaskTitle(canon.Title) {
			if orphan.Title != "" && !isGenericTaskTitle(orphan.Title) {
				canon.Title = orphan.Title
			}
		}
		if canon.Command == "" && orphan.Command != "" {
			canon.Command = orphan.Command
		}
		if canon.LiveActivity == "" && orphan.LiveActivity != "" {
			canon.LiveActivity = orphan.LiveActivity
		}
	}
	delete(t.activeTasks, rawTaskID)
	if orphan != nil && (orphan.Status == protocol.BackgroundTaskRunning || orphan.Status == protocol.BackgroundTaskWaiting) {
		return rawTaskID
	}
	return ""
}

func (t *claudeActiveTurn) emitOrphanTaskClosed(orphanTaskID, callID string) {
	if orphanTaskID == "" {
		return
	}
	t.cb.emit(protocol.StreamEvent{
		Type:        "task_completed",
		TurnID:      t.req.TurnID,
		BlockID:     "task-" + orphanTaskID,
		TaskID:      orphanTaskID,
		CallID:      callID,
		Status:      string(protocol.BackgroundTaskCompleted),
		CompletedAt: nowRFC3339(),
	})
}

func compatibleTaskKinds(a, b protocol.BackgroundTaskKind) bool {
	if a == b || a == "" || b == "" {
		return true
	}
	// Claude Code's background_tasks_changed frame reports Monitor tasks as local_bash/shell.
	return (a == protocol.BackgroundTaskShell && b == protocol.BackgroundTaskMonitor) ||
		(a == protocol.BackgroundTaskMonitor && b == protocol.BackgroundTaskShell)
}

// matchUnboundToolTaskLocked finds a running tool_use-backed task that has not yet been bound
// to a native Claude task_id and matches the incoming native frame by command or non-generic title.
func (t *claudeActiveTurn) matchUnboundToolTaskLocked(kind protocol.BackgroundTaskKind, title, command string) string {
	normCmd := strings.TrimSpace(command)
	normTitle := strings.TrimSpace(title)
	hasTitle := normTitle != "" && !isGenericTaskTitle(normTitle)

	bestID := ""
	bestStarted := ""
	bestScore := 0

	for id, task := range t.activeTasks {
		if task == nil || task.CallID == "" {
			continue
		}
		if task.Status != protocol.BackgroundTaskRunning && task.Status != protocol.BackgroundTaskWaiting {
			continue
		}
		if t.canonToNativeTask[id] != "" {
			continue
		}
		score := 0
		if normCmd != "" && strings.TrimSpace(task.Command) == normCmd {
			score = 2
		} else if hasTitle && compatibleTaskKinds(task.Kind, kind) && strings.EqualFold(strings.TrimSpace(task.Title), normTitle) {
			score = 1
		}
		if score == 0 {
			continue
		}
		if score > bestScore ||
			(score == bestScore && (bestID == "" || task.StartedAt < bestStarted || (task.StartedAt == bestStarted && id < bestID))) {
			bestScore = score
			bestID = id
			bestStarted = task.StartedAt
		}
	}
	return bestID
}

func (t *claudeActiveTurn) upsertSystemTaskStart(
	rawTaskID, callID string,
	kind protocol.BackgroundTaskKind,
	title, role, model, command, liveAct string,
) string {
	now := nowRFC3339()

	t.stateMu.Lock()
	// Check if an existing task already matches callID or rawTaskID.
	var canonID string
	for _, cand := range []string{callID, rawTaskID} {
		if cand == "" {
			continue
		}
		if mapped, ok := t.taskAliasToCanon[cand]; ok {
			canonID = mapped
			break
		}
		if _, ok := t.activeTasks[cand]; ok {
			canonID = cand
			break
		}
	}
	// If the native frame arrived without tool_use_id (e.g. background_tasks_changed before task_started),
	// bind to the matching unbound tool_use task instead of spawning a duplicate orphan block.
	if canonID == "" && callID == "" && rawTaskID != "" {
		canonID = t.matchUnboundToolTaskLocked(kind, title, command)
	}

	if canonID != "" {
		var orphanToClose string
		if rawTaskID != "" {
			orphanToClose = t.bindNativeTaskAliasLocked(rawTaskID, canonID)
		}
		if callID != "" {
			t.taskAliasToCanon[callID] = canonID
		}
		existing := t.activeTasks[canonID]
		if existing != nil {
			if title != "" && (existing.Title == "" || isGenericTaskTitle(existing.Title)) {
				existing.Title = title
			}
			if role != "" && existing.Role == "" {
				existing.Role = role
			}
			if model != "" && existing.Model != model {
				existing.Model = model
			}
			if command != "" && existing.Command == "" {
				existing.Command = command
			}
			if liveAct != "" {
				existing.LiveActivity = liveAct
			}
			snapshot := cloneBackgroundTask(existing)
			t.stateMu.Unlock()

			if orphanToClose != "" {
				t.emitOrphanTaskClosed(orphanToClose, existing.CallID)
			}

			t.cb.emit(protocol.StreamEvent{
				Type:         "task_updated",
				TurnID:       t.req.TurnID,
				BlockID:      "task-" + canonID,
				TaskID:       canonID,
				CallID:       existing.CallID,
				Task:         snapshot,
				LiveActivity: snapshot.LiveActivity,
			})
			return canonID
		}
	}

	canonID = firstNonEmpty(callID, rawTaskID, uuid.NewString())
	if title == "" {
		switch kind {
		case protocol.BackgroundTaskShell:
			title = firstNonEmpty(truncateString(command, 72), "Background Shell")
		case protocol.BackgroundTaskMonitor:
			title = firstNonEmpty(truncateString(command, 72), "Monitor")
		default:
			title = firstNonEmpty(role, "Subagent")
		}
	}
	if liveAct == "" {
		switch kind {
		case protocol.BackgroundTaskShell:
			liveAct = "Running in background…"
		case protocol.BackgroundTaskMonitor:
			liveAct = "Monitoring…"
		default:
			liveAct = "Thinking"
		}
	}

	task := &protocol.BackgroundTask{
		ID:           canonID,
		TaskID:       canonID,
		ThreadID:     t.req.ThreadID,
		TurnID:       t.req.TurnID,
		CallID:       callID,
		Kind:         kind,
		Title:        title,
		Role:         role,
		Model:        firstNonEmpty(model, func() string { if kind == protocol.BackgroundTaskSubagent { return t.req.Model }; return "" }()),
		Harness:      protocol.HarnessClaudeCode,
		Status:       protocol.BackgroundTaskRunning,
		LiveActivity: liveAct,
		Command:      command,
		StartedAt:    now,
	}
	t.activeTasks[canonID] = task
	if callID == "" || kind == protocol.BackgroundTaskMonitor || kind == protocol.BackgroundTaskShell {
		t.bgTasks[canonID] = true
	}
	t.taskAliasToCanon[canonID] = canonID
	if rawTaskID != "" {
		t.taskAliasToCanon[rawTaskID] = canonID
		t.canonToNativeTask[canonID] = rawTaskID
	}
	if callID != "" {
		t.taskAliasToCanon[callID] = canonID
	}
	snapshot := cloneBackgroundTask(task)
	t.stateMu.Unlock()

	t.cb.emit(protocol.StreamEvent{
		Type:         "task_started",
		TurnID:       t.req.TurnID,
		BlockID:      "task-" + canonID,
		TaskID:       canonID,
		CallID:       callID,
		Kind:         snapshot.Kind,
		Title:        snapshot.Title,
		Role:         snapshot.Role,
		Model:        snapshot.Model,
		Command:      snapshot.Command,
		Task:         snapshot,
		LiveActivity: liveAct,
		StartedAt:    now,
	})
	return canonID
}

// handleUserTaskNotifications applies Claude Code's plain-text `<task-notification>` user frames.
// One block may name several task ids. Each id is matched, in order, to:
//  1. a task tracked by this turn → completed/stopped in place (idempotent with system frames);
//  2. a task from an earlier turn of the thread (Callbacks.LookupTask, e.g. the restart replay
//     "N background agents didn't finish before the previous session ended") → that existing row
//     is updated instead of creating a new one;
//  3. otherwise, only when the summary names it, a row titled from the summary.
//
// A notification for an id nobody knows and no title is dropped rather than shown as a bare
// "Subagent" row.
func (t *claudeActiveTurn) handleUserTaskNotifications(text string) {
	for _, n := range claudeevents.ParseTaskNotifications(text) {
		ids := n.TaskIDs
		if len(ids) == 0 {
			ids = []string{n.ToolUseID}
		}
		for _, rawTaskID := range ids {
			callID := ""
			if len(n.TaskIDs) <= 1 {
				callID = n.ToolUseID
			}
			t.applyTaskNotification(n, rawTaskID, callID)
		}
	}
}

func (t *claudeActiveTurn) applyTaskNotification(n claudeevents.TaskNotification, rawTaskID, callID string) {
	finalStatus := mapBackgroundTaskStatus(n.Status, false)
	if finalStatus == "" || finalStatus == protocol.BackgroundTaskRunning || finalStatus == protocol.BackgroundTaskWaiting {
		finalStatus = protocol.BackgroundTaskCompleted
	}
	interrupted := finalStatus == protocol.BackgroundTaskStopped && n.PreviousSessionEnded()
	summary := n.Summary
	if len(n.TaskIDs) > 1 && n.Titles[rawTaskID] != "" {
		// A shared multi-task summary reads oddly on one row; keep it short and specific.
		summary = "Didn't finish before the previous session ended"
		if !interrupted {
			summary = ""
		}
	}
	completedAt := nowRFC3339()

	var canonID string
	for _, cand := range []string{callID, rawTaskID} {
		if id, ok := t.lookupActiveTask(cand); ok {
			canonID = id
			break
		}
	}

	if canonID != "" {
		t.stateMu.Lock()
		task := t.activeTasks[canonID]
		if task == nil || (task.Status != protocol.BackgroundTaskRunning && task.Status != protocol.BackgroundTaskWaiting) {
			t.stateMu.Unlock()
			return
		}
		if rawTaskID != "" {
			t.taskAliasToCanon[rawTaskID] = canonID
			t.canonToNativeTask[canonID] = rawTaskID
		}
		task.Status = finalStatus
		task.LiveActivity = ""
		task.CompletedAt = completedAt
		if summary != "" {
			task.Summary = summary
		}
		if tu := n.Usage.TurnUsage(); tu != nil {
			task.Usage = tu
		}
		markInterrupted(task, interrupted)
		snapshot := cloneBackgroundTask(task)
		snapshot.Steps = nil
		resolvedCallID := firstNonEmpty(callID, task.CallID)
		t.scheduleCloseIfIdleLocked()
		t.stateMu.Unlock()

		errText := ""
		if finalStatus == protocol.BackgroundTaskError {
			errText = firstNonEmpty(summary, n.Result, "Task failed")
		}
		t.cb.emit(protocol.StreamEvent{
			Type:        "task_completed",
			TurnID:      t.req.TurnID,
			BlockID:     "task-" + canonID,
			TaskID:      canonID,
			CallID:      resolvedCallID,
			Status:      string(finalStatus),
			Summary:     firstNonEmpty(summary, summarizeTaskOutput(n.Result)),
			Output:      n.Result,
			Error:       errText,
			CompletedAt: completedAt,
			Task:        snapshot,
		})
		return
	}

	// Not part of this turn: a task from an earlier turn (restart replay or late completion).
	if prior := t.cb.lookupTask(firstNonEmpty(rawTaskID, callID), n.Titles[rawTaskID]); prior != nil {
		t.stateMu.Lock()
		if prev, seen := t.seenForeignTasks[prior.ID]; seen && prev == string(finalStatus) {
			t.stateMu.Unlock()
			return
		}
		t.seenForeignTasks[prior.ID] = string(finalStatus)
		t.stateMu.Unlock()

		updated := *prior
		updated.Status = finalStatus
		updated.LiveActivity = ""
		if updated.CompletedAt == "" {
			updated.CompletedAt = completedAt
		}
		if summary != "" && (updated.Summary == "" || finalStatus != protocol.BackgroundTaskStopped) {
			updated.Summary = summary
		}
		if updated.AgentID == "" && updated.Kind == protocol.BackgroundTaskSubagent && rawTaskID != "" && rawTaskID != updated.ID && rawTaskID != updated.CallID {
			updated.AgentID = rawTaskID
		}
		if title := n.Titles[rawTaskID]; title != "" && isGenericTaskTitle(updated.Title) {
			updated.Title = title
		}
		markInterrupted(&updated, interrupted)
		if t.cb.UpdatePriorTask != nil {
			t.cb.UpdatePriorTask(updated, protocol.StreamEvent{
				Type:        "task_completed",
				TurnID:      updated.TurnID,
				TaskID:      updated.ID,
				CallID:      updated.CallID,
				Status:      string(finalStatus),
				Summary:     updated.Summary,
				Output:      n.Result,
				CompletedAt: updated.CompletedAt,
				Task:        cloneBackgroundTask(&updated),
			})
		}
		return
	}

	// Unknown everywhere: only surface it when the summary gives it a real name.
	title := n.Titles[rawTaskID]
	if title == "" || rawTaskID == "" {
		return
	}
	t.stateMu.Lock()
	if _, seen := t.seenForeignTasks[rawTaskID]; seen {
		t.stateMu.Unlock()
		return
	}
	t.seenForeignTasks[rawTaskID] = string(finalStatus)
	t.stateMu.Unlock()
	task := &protocol.BackgroundTask{
		ID:          rawTaskID,
		TaskID:      rawTaskID,
		ThreadID:    t.req.ThreadID,
		TurnID:      t.req.TurnID,
		Kind:        protocol.BackgroundTaskSubagent,
		Title:       title,
		Harness:     protocol.HarnessClaudeCode,
		Status:      finalStatus,
		Summary:     summary,
		StartedAt:   completedAt,
		CompletedAt: completedAt,
	}
	if interrupted {
		task.AgentID = rawTaskID
	}
	markInterrupted(task, interrupted)
	t.cb.emit(protocol.StreamEvent{
		Type:      "task_started",
		TurnID:    t.req.TurnID,
		BlockID:   "task-" + rawTaskID,
		TaskID:    rawTaskID,
		Kind:      task.Kind,
		Title:     title,
		Task:      cloneBackgroundTask(task),
		StartedAt: completedAt,
	})
	t.cb.emit(protocol.StreamEvent{
		Type:        "task_completed",
		TurnID:      t.req.TurnID,
		BlockID:     "task-" + rawTaskID,
		TaskID:      rawTaskID,
		Status:      string(finalStatus),
		Summary:     summary,
		CompletedAt: completedAt,
		Task:        cloneBackgroundTask(task),
	})
}

// markInterrupted flags a task that the harness session ended under (not a user stop). A
// subagent with a native agent id can be continued via SendMessage, so it is resumable.
func markInterrupted(task *protocol.BackgroundTask, interrupted bool) {
	if task == nil || !interrupted {
		return
	}
	task.Interrupted = true
	if task.Kind == protocol.BackgroundTaskSubagent && task.AgentID != "" {
		task.Resumable = true
	}
}

func (t *claudeActiveTurn) resolveOrCreateSystemTask(
	rawTaskID, callID string,
	kind protocol.BackgroundTaskKind,
	title, role, model, command, liveAct string,
) string {
	for _, cand := range []string{rawTaskID, callID} {
		if cand == "" {
			continue
		}
		if canon, ok := t.lookupActiveTask(cand); ok {
			return canon
		}
	}
	return t.upsertSystemTaskStart(rawTaskID, callID, kind, title, role, model, command, liveAct)
}

func firstNonEmptyPreserveWhitespace(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func extractProgressActivity(direct, lastTool string, rawProgress json.RawMessage) string {
	if direct != "" {
		return direct
	}
	if len(rawProgress) > 0 {
		var s string
		if json.Unmarshal(rawProgress, &s) == nil && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
		var obj struct {
			Message      string `json:"message"`
			Summary      string `json:"summary"`
			Activity     string `json:"activity"`
			LastToolName string `json:"last_tool_name"`
			LastTool     string `json:"lastToolName"`
		}
		if json.Unmarshal(rawProgress, &obj) == nil {
			if act := firstNonEmpty(obj.Activity, obj.Summary, obj.Message); act != "" {
				return act
			}
			if lt := firstNonEmpty(obj.LastToolName, obj.LastTool); lt != "" {
				return "Using " + lt
			}
		}
	}
	if lastTool != "" {
		return "Using " + lastTool
	}
	return ""
}
