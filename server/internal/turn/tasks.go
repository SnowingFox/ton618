package turn

import (
	"context"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// lookupThreadTask finds a task block recorded on threadID by task id, native agent id or tool
// call id. When no id matches and title is set, it falls back to the most recent subagent task
// with exactly that title (rows created before agent ids were captured). Returns nil if unknown.
func (c *Coordinator) lookupThreadTask(ctx context.Context, threadID, id, title string) *protocol.BackgroundTask {
	blk := c.findTaskBlock(ctx, threadID, id, title)
	if blk == nil || blk.Task == nil {
		return nil
	}
	task := *blk.Task
	if task.ID == "" {
		task.ID = strings.TrimPrefix(blk.ID, "task-")
	}
	if task.TurnID == "" {
		task.TurnID = blk.TurnID
	}
	return &task
}

func (c *Coordinator) findTaskBlock(ctx context.Context, threadID, id, title string) *protocol.ChatBlock {
	blocks, err := c.store.ListBlocks(ctx, threadID)
	if err != nil {
		return nil
	}
	id = strings.TrimSpace(id)
	title = strings.TrimSpace(title)
	if id != "" {
		for i := len(blocks) - 1; i >= 0; i-- {
			b := blocks[i]
			if b.Kind != protocol.BlockKindTask || b.Task == nil {
				continue
			}
			if b.ID == "task-"+id || b.ID == id || b.Task.ID == id || b.Task.TaskID == id ||
				b.Task.AgentID == id || b.Task.CallID == id {
				return &blocks[i]
			}
		}
	}
	if title != "" {
		for i := len(blocks) - 1; i >= 0; i-- {
			b := blocks[i]
			if b.Kind == protocol.BlockKindTask && b.Task != nil && b.Task.Kind == protocol.BackgroundTaskSubagent &&
				strings.EqualFold(strings.TrimSpace(b.Task.Title), title) {
				return &blocks[i]
			}
		}
	}
	return nil
}

// updatePriorTask persists a harness update to a task block from an earlier turn of the thread
// (e.g. Claude's post-resume "didn't finish before the previous session ended" notification)
// and broadcasts the event, keeping the row where it was instead of adding a new one.
func (c *Coordinator) updatePriorTask(ctx context.Context, threadID string, task protocol.BackgroundTask, ev protocol.StreamEvent) {
	blk := c.findTaskBlock(ctx, threadID, task.ID, "")
	if blk == nil {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	cp := task
	blk.Task = &cp
	blk.Title = cp.Title
	blk.Status = string(cp.Status)
	if cp.CompletedAt != "" {
		blk.CompletedAt = cp.CompletedAt
	}
	blk.UpdatedAt = now
	if _, err := c.store.UpsertBlock(ctx, *blk); err != nil {
		return
	}
	ev.BlockID = blk.ID
	ev.TurnID = blk.TurnID
	ev.TaskID = cp.ID
	if rec, err := c.store.AppendEvent(ctx, threadID, blk.TurnID, ev.Type, ev); err == nil && c.broadcaster != nil {
		c.broadcaster.BroadcastThreadEvent(rec)
	}
}
