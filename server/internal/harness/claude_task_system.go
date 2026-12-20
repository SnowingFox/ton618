package harness

import (
	"encoding/json"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/harness/claudeevents"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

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
