package harness

import (
	"strings"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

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
		ID:       canonID,
		TaskID:   canonID,
		ThreadID: t.req.ThreadID,
		TurnID:   t.req.TurnID,
		CallID:   callID,
		Kind:     kind,
		Title:    title,
		Role:     role,
		Model: firstNonEmpty(model, func() string {
			if kind == protocol.BackgroundTaskSubagent {
				return t.req.Model
			}
			return ""
		}()),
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
