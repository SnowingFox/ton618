package turn

import (
	"context"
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
	n.blocks.Each(func(blk *protocol.ChatBlock) bool {
		if isOpenTask(blk) {
			open = append(open, *blk.Task)
			blockIDs = append(blockIDs, blk.ID)
		}
		return true
	})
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
	open := false
	n.blocks.Each(func(blk *protocol.ChatBlock) bool {
		open = isOpenTask(blk)
		return !open
	})
	return open
}

func isOpenTask(blk *protocol.ChatBlock) bool {
	return blk.Kind == protocol.BlockKindTask && blk.Task != nil &&
		(blk.Task.Status == protocol.BackgroundTaskRunning || blk.Task.Status == protocol.BackgroundTaskWaiting)
}
