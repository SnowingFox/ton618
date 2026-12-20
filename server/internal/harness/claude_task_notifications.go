package harness

import (
	"github.com/SnowingFox/ton618/server/internal/harness/claudeevents"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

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
