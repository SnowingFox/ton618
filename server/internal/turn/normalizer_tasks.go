package turn

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// FinalizeOpenTasks emits explicit `task_completed` events for any task blocks belonging to this turn
// that are still `running` or `waiting` when the turn ends (so open UIs receive task_completed live).
// Tasks that finished without an explicit completion event are marked `stopped` because their harness
// process has ended (unless already finalized via tool_result / task_notification).
func (n *Normalizer) FinalizeOpenTasks(ctx context.Context, status protocol.BackgroundTaskStatus) {
	n.finalizeOpenTasks(ctx, status, false)
}

// InterruptOpenTasks finalizes still-running tasks as stopped because the harness session ended
// under them (process exit, server shutdown), not because the user stopped them. They are marked
// Interrupted, and subagents with a native agent id are Resumable.
func (n *Normalizer) InterruptOpenTasks(ctx context.Context) {
	n.finalizeOpenTasks(ctx, protocol.BackgroundTaskStopped, true)
}

func (n *Normalizer) finalizeOpenTasks(ctx context.Context, status protocol.BackgroundTaskStatus, interrupted bool) {
	if status == "" {
		status = protocol.BackgroundTaskStopped
	}
	n.mu.Lock()
	var open []protocol.BackgroundTask
	var blockIDs []string
	for _, blk := range n.blocks {
		if blk.Kind != protocol.BlockKindTask || blk.Task == nil {
			continue
		}
		if blk.Task.Status == protocol.BackgroundTaskRunning || blk.Task.Status == protocol.BackgroundTaskWaiting {
			open = append(open, *blk.Task)
			blockIDs = append(blockIDs, blk.ID)
		}
	}
	n.mu.Unlock()

	now := time.Now().UTC().Format(time.RFC3339Nano)
	for i, task := range open {
		ev := protocol.StreamEvent{
			Type:        "task_completed",
			TurnID:      n.turnID,
			BlockID:     blockIDs[i],
			TaskID:      task.ID,
			CallID:      task.CallID,
			Status:      string(status),
			CompletedAt: now,
		}
		if interrupted {
			snap := task
			snap.Status = status
			snap.LiveActivity = ""
			snap.CompletedAt = now
			snap.Interrupted = true
			snap.Resumable = snap.Kind == protocol.BackgroundTaskSubagent && snap.AgentID != ""
			ev.Task = &snap
			ev.Summary = "Didn't finish before the session ended"
		}
		_, _ = n.Emit(ctx, ev)
	}
}

// HasOpenTasks reports whether any task block of this turn is still running or waiting.
func (n *Normalizer) HasOpenTasks() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, blk := range n.blocks {
		if blk.Kind == protocol.BlockKindTask && blk.Task != nil &&
			(blk.Task.Status == protocol.BackgroundTaskRunning || blk.Task.Status == protocol.BackgroundTaskWaiting) {
			return true
		}
	}
	return false
}

func (n *Normalizer) applyTaskStartedLocked(ev protocol.StreamEvent, seq int64, ts string) []protocol.ChatBlock {
	var flush []protocol.ChatBlock
	flush = append(flush, n.closeStreamingLocked(true, true, ts)...)
	taskID := strings.TrimSpace(ev.TaskID)
	if taskID == "" && ev.Task != nil {
		taskID = strings.TrimSpace(ev.Task.ID)
	}
	if taskID == "" {
		taskID = strings.TrimSpace(ev.CallID)
	}
	if taskID == "" {
		return flush
	}
	id := ev.BlockID
	if id == "" {
		id = "task-" + taskID
	}
	var task protocol.BackgroundTask
	if ev.Task != nil {
		task = *ev.Task
		if len(ev.Task.Steps) > 0 {
			task.Steps = make([]protocol.ChatBlock, len(ev.Task.Steps))
			copy(task.Steps, ev.Task.Steps)
		}
	}
	task.ID = taskID
	task.TaskID = taskID
	if task.ThreadID == "" {
		task.ThreadID = n.threadID
	}
	if task.TurnID == "" {
		task.TurnID = ev.TurnID
	}
	if task.CallID == "" {
		task.CallID = ev.CallID
	}
	if task.Kind == "" {
		task.Kind = protocol.BackgroundTaskSubagent
	}
	if task.Title == "" {
		task.Title = "Background Task"
	}
	if task.Status == "" {
		task.Status = protocol.BackgroundTaskRunning
	}
	if task.LiveActivity == "" && ev.LiveActivity != "" {
		task.LiveActivity = ev.LiveActivity
	}
	if task.StartedAt == "" {
		if ev.StartedAt != "" {
			task.StartedAt = ev.StartedAt
		} else {
			task.StartedAt = ts
		}
	}

	blk, exists := n.blocks[id]
	if !exists || blk.Task == nil {
		blk = &protocol.ChatBlock{
			ID:        id,
			ThreadID:  n.threadID,
			TurnID:    ev.TurnID,
			Kind:      protocol.BlockKindTask,
			Seq:       seq,
			CallID:    task.CallID,
			Title:     task.Title,
			Status:    string(task.Status),
			StartedAt: task.StartedAt,
			Task:      &task,
			CreatedAt: ts,
			UpdatedAt: ts,
		}
		n.blocks[id] = blk
	} else {
		mergeBackgroundTaskMetadata(blk.Task, &task)
		blk.Title = blk.Task.Title
		blk.Status = string(blk.Task.Status)
		blk.UpdatedAt = ts
	}
	n.taskBlockByTaskID[taskID] = id
	flush = append(flush, cloneChatBlock(blk))
	delete(n.dirty, id)
	return flush
}

func (n *Normalizer) applyTaskUpdatedLocked(ev protocol.StreamEvent, seq int64, ts string) []protocol.ChatBlock {
	var flush []protocol.ChatBlock
	taskID := strings.TrimSpace(ev.TaskID)
	if taskID == "" && ev.Task != nil {
		taskID = strings.TrimSpace(ev.Task.ID)
	}
	if taskID == "" {
		taskID = strings.TrimSpace(ev.CallID)
	}
	if taskID == "" {
		return flush
	}
	id := ev.BlockID
	if id == "" {
		id = "task-" + taskID
	}
	blk, exists := n.blocks[id]
	if !exists || blk.Task == nil {
		task := &protocol.BackgroundTask{
			ID:        taskID,
			TaskID:    taskID,
			ThreadID:  n.threadID,
			TurnID:    ev.TurnID,
			CallID:    ev.CallID,
			Kind:      protocol.BackgroundTaskSubagent,
			Title:     "Background Task",
			Status:    protocol.BackgroundTaskRunning,
			StartedAt: ts,
		}
		if ev.Task != nil {
			mergeBackgroundTaskMetadata(task, ev.Task)
		}
		blk = &protocol.ChatBlock{
			ID:        id,
			ThreadID:  n.threadID,
			TurnID:    ev.TurnID,
			Kind:      protocol.BlockKindTask,
			Seq:       seq,
			CallID:    task.CallID,
			Title:     task.Title,
			Status:    string(task.Status),
			StartedAt: task.StartedAt,
			Task:      task,
			CreatedAt: ts,
			UpdatedAt: ts,
		}
		n.blocks[id] = blk
		n.taskBlockByTaskID[taskID] = id
	} else if ev.Task != nil {
		mergeBackgroundTaskMetadata(blk.Task, ev.Task)
	}

	if ev.LiveActivity != "" {
		blk.Task.LiveActivity = ev.LiveActivity
	}
	if ev.Status != "" {
		blk.Task.Status = protocol.BackgroundTaskStatus(ev.Status)
	}
	if ev.Summary != "" {
		blk.Task.Summary = ev.Summary
	}
	if ev.OutputDelta != "" {
		blk.Task.Output = capTaskOutput(blk.Task.Output + ev.OutputDelta)
	}
	if ev.Step != nil {
		upsertTaskStep(blk.Task, ev.Step, n.threadID, ev.TurnID, seq, ts)
	}
	blk.Title = blk.Task.Title
	blk.Status = string(blk.Task.Status)
	blk.UpdatedAt = ts

	shouldFlush := !exists || ev.Task != nil || ev.Status != "" ||
		(ev.Step != nil && (ev.Step.Streaming == nil || !*ev.Step.Streaming))
	if shouldFlush {
		flush = append(flush, cloneChatBlock(blk))
		delete(n.dirty, id)
	} else {
		n.dirty[id] = true
	}
	return flush
}

func (n *Normalizer) applyTaskCompletedLocked(ev protocol.StreamEvent, seq int64, ts string) []protocol.ChatBlock {
	var flush []protocol.ChatBlock
	taskID := strings.TrimSpace(ev.TaskID)
	if taskID == "" && ev.Task != nil {
		taskID = strings.TrimSpace(ev.Task.ID)
	}
	if taskID == "" {
		taskID = strings.TrimSpace(ev.CallID)
	}
	if taskID == "" {
		return flush
	}
	id := ev.BlockID
	if id == "" {
		id = "task-" + taskID
	}
	blk, exists := n.blocks[id]
	if !exists || blk.Task == nil {
		task := &protocol.BackgroundTask{
			ID:        taskID,
			TaskID:    taskID,
			ThreadID:  n.threadID,
			TurnID:    ev.TurnID,
			CallID:    ev.CallID,
			Kind:      protocol.BackgroundTaskSubagent,
			Title:     "Background Task",
			Status:    protocol.BackgroundTaskCompleted,
			StartedAt: ts,
		}
		if ev.Task != nil {
			mergeBackgroundTaskMetadata(task, ev.Task)
		}
		blk = &protocol.ChatBlock{
			ID:        id,
			ThreadID:  n.threadID,
			TurnID:    ev.TurnID,
			Kind:      protocol.BlockKindTask,
			Seq:       seq,
			CallID:    task.CallID,
			Title:     task.Title,
			Status:    string(task.Status),
			StartedAt: task.StartedAt,
			Task:      task,
			CreatedAt: ts,
			UpdatedAt: ts,
		}
		n.blocks[id] = blk
		n.taskBlockByTaskID[taskID] = id
	} else if ev.Task != nil {
		mergeBackgroundTaskMetadata(blk.Task, ev.Task)
	}

	finalStatus := protocol.BackgroundTaskStatus(ev.Status)
	if finalStatus == "" {
		if ev.Error != "" {
			finalStatus = protocol.BackgroundTaskError
		} else {
			finalStatus = protocol.BackgroundTaskCompleted
		}
	}
	completedAt := ev.CompletedAt
	if completedAt == "" {
		completedAt = ts
	}
	blk.Task.Status = finalStatus
	blk.Task.LiveActivity = ""
	blk.Task.CompletedAt = completedAt
	if ev.Summary != "" {
		blk.Task.Summary = ev.Summary
	}
	if ev.Output != nil {
		outStr := ""
		if s, ok := ev.Output.(string); ok {
			outStr = s
		} else {
			outStr = fmt.Sprint(ev.Output)
		}
		if outStr != "" {
			blk.Task.Output = capTaskOutput(outStr)
		}
	}
	if ev.Error != "" {
		blk.Error = ev.Error
		blk.Task.Error = ev.Error
		if blk.Task.Summary == "" {
			blk.Task.Summary = ev.Error
		}
	}
	fl := false
	for i := range blk.Task.Steps {
		if blk.Task.Steps[i].Streaming != nil && *blk.Task.Steps[i].Streaming {
			blk.Task.Steps[i].Streaming = &fl
		}
	}
	blk.Title = blk.Task.Title
	blk.Status = string(finalStatus)
	blk.CompletedAt = completedAt
	blk.UpdatedAt = ts
	flush = append(flush, cloneChatBlock(blk))
	delete(n.dirty, id)
	return flush
}

const maxTaskOutputBytes = 512 * 1024

func capTaskOutput(s string) string {
	if len(s) <= maxTaskOutputBytes {
		return s
	}
	return s[:maxTaskOutputBytes] + "\n... [output truncated at 512 KiB]\n"
}

func mergeBackgroundTaskMetadata(dst, src *protocol.BackgroundTask) {
	if dst == nil || src == nil {
		return
	}
	if src.CallID != "" && dst.CallID == "" {
		dst.CallID = src.CallID
	}
	if src.Kind != "" {
		dst.Kind = src.Kind
	}
	if src.Title != "" {
		dst.Title = src.Title
	}
	if src.Role != "" {
		dst.Role = src.Role
	}
	if src.Model != "" {
		dst.Model = src.Model
	}
	if src.Harness != "" {
		dst.Harness = src.Harness
	}
	if src.Status != "" {
		dst.Status = src.Status
	}
	if src.LiveActivity != "" {
		dst.LiveActivity = src.LiveActivity
	}
	if src.Summary != "" {
		dst.Summary = src.Summary
	}
	if src.Command != "" {
		dst.Command = src.Command
	}
	if src.Output != "" && dst.Output == "" {
		dst.Output = capTaskOutput(src.Output)
	}
	if src.StartedAt != "" && dst.StartedAt == "" {
		dst.StartedAt = src.StartedAt
	}
	if src.CompletedAt != "" {
		dst.CompletedAt = src.CompletedAt
	}
	if src.Prompt != "" {
		dst.Prompt = src.Prompt
	}
	if src.SubagentType != "" {
		dst.SubagentType = src.SubagentType
	}
	if src.AgentID != "" {
		dst.AgentID = src.AgentID
	}
	if src.Usage != nil {
		u := *src.Usage
		dst.Usage = &u
	}
	if len(src.Messages) > 0 {
		dst.Messages = append([]protocol.SubagentMessage(nil), src.Messages...)
	}
	if src.ParentTaskID != "" {
		dst.ParentTaskID = src.ParentTaskID
	}
	if src.ResumedFrom != "" {
		dst.ResumedFrom = src.ResumedFrom
	}
	if src.Interrupted {
		dst.Interrupted = true
	}
	if src.Resumable {
		dst.Resumable = true
	}
	if src.Status == protocol.BackgroundTaskRunning {
		// Running again (resumed): the previous interruption no longer applies.
		dst.Interrupted = false
		dst.Resumable = false
	}
}

func upsertTaskStep(task *protocol.BackgroundTask, incoming *protocol.ChatBlock, threadID, turnID string, seq int64, ts string) {
	if task == nil || incoming == nil {
		return
	}
	step := cloneChatBlock(incoming)
	if step.ID == "" {
		step.ID = fmt.Sprintf("step-%s-%d", task.ID, seq)
	}
	if step.ThreadID == "" {
		step.ThreadID = threadID
	}
	if step.TurnID == "" {
		step.TurnID = turnID
	}
	if step.Seq == 0 {
		step.Seq = seq
	}
	if step.CreatedAt == "" {
		step.CreatedAt = ts
	}
	step.UpdatedAt = ts

	for i := range task.Steps {
		if task.Steps[i].ID == step.ID {
			prev := task.Steps[i]
			if step.Kind == "" {
				step.Kind = prev.Kind
			}
			if step.Seq == 0 {
				step.Seq = prev.Seq
			} else if prev.Seq > 0 {
				step.Seq = prev.Seq
			}
			if prev.CreatedAt != "" {
				step.CreatedAt = prev.CreatedAt
			}
			if step.CallID == "" {
				step.CallID = prev.CallID
			}
			if step.ToolName == "" {
				step.ToolName = prev.ToolName
			}
			if step.Category == "" {
				step.Category = prev.Category
			}
			if len(step.Input) == 0 && len(prev.Input) > 0 {
				step.Input = prev.Input
			}
			if step.StartedAt == "" {
				step.StartedAt = prev.StartedAt
			}
			if step.Content == "" && prev.Content != "" && (step.Kind == protocol.BlockKindText || step.Kind == protocol.BlockKindThinking) {
				step.Content = prev.Content
			}
			if step.Title == "" {
				step.Title = prev.Title
			}
			task.Steps[i] = step
			return
		}
	}
	task.Steps = append(task.Steps, step)
}
