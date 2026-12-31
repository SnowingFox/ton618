package turn

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/hiddentoken"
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
	blocks, err := c.blocksOfKind(ctx, threadID, protocol.BlockKindTask)
	if err != nil {
		return nil
	}
	id = strings.TrimSpace(id)
	title = strings.TrimSpace(title)
	if id != "" {
		// The row that owns a native agent id wins over a row merely keyed by it (a bare row an
		// older build created from a restart replay), newest first so a resumed run is found.
		for i := len(blocks) - 1; i >= 0; i-- {
			b := blocks[i]
			if b.Kind == protocol.BlockKindTask && b.Task != nil && b.Task.AgentID == id {
				return &blocks[i]
			}
		}
		for i := len(blocks) - 1; i >= 0; i-- {
			b := blocks[i]
			if b.Kind != protocol.BlockKindTask || b.Task == nil {
				continue
			}
			if b.ID == "task-"+id || b.ID == id || b.Task.ID == id || b.Task.TaskID == id || b.Task.CallID == id {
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
	ev = hiddentoken.In(ev)
	cp := hiddentoken.In(task)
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

// ErrTaskNotResumable is returned when a task cannot be continued (not a Claude Code subagent,
// no native agent id, or still running).
var ErrTaskNotResumable = errors.New("task is not resumable")

// ResumeResult describes how a resume request was delivered: as a steer into the live turn, or
// as a new turn.
type ResumeResult struct {
	TaskID string
	Send   SendResult
}

// ResumeTaskPrompt is the instruction that asks the parent Claude Code session to continue a
// stopped background subagent through SendMessage.
func ResumeTaskPrompt(title, agentID, message string) string {
	text := fmt.Sprintf("Resume the background subagent %q (agentId %s) using the SendMessage tool (to: %q) and continue its work", title, agentID, agentID)
	if m := strings.TrimSpace(message); m != "" {
		text += ": " + m
	}
	return text + "."
}

// ResumeTask continues a stopped or interrupted Claude Code subagent. The parent session is
// asked to SendMessage the agent: steered into the live turn when one accepts input, otherwise
// as a new turn. The resumed run shows up as a task with ResumedFrom pointing at taskID.
func (c *Coordinator) ResumeTask(ctx context.Context, threadID, taskID, message string) (ResumeResult, error) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return ResumeResult{}, ErrTaskNotFound
	}
	blk := c.findTaskBlock(ctx, threadID, taskID, "")
	if blk == nil || blk.Task == nil {
		return ResumeResult{}, ErrTaskNotFound
	}
	task := blk.Task
	if task.Kind != protocol.BackgroundTaskSubagent || strings.TrimSpace(task.AgentID) == "" ||
		(task.Harness != "" && task.Harness != protocol.HarnessClaudeCode) {
		return ResumeResult{}, ErrTaskNotResumable
	}
	if task.Status == protocol.BackgroundTaskRunning || task.Status == protocol.BackgroundTaskWaiting {
		return ResumeResult{}, ErrTaskNotResumable
	}
	title := strings.TrimSpace(task.Title)
	if title == "" {
		title = "Subagent"
	}
	res, err := c.SendOrSteer(ctx, threadID, StartTurnInput{
		Message: ResumeTaskPrompt(title, task.AgentID, message),
		UserID:  SenderFrom(ctx), // the resume note is the caller's text
	}.CausedAs(auth.CauseOf(ctx)))
	if err != nil {
		return ResumeResult{}, err
	}
	return ResumeResult{TaskID: firstNonEmptyString(task.ID, strings.TrimPrefix(blk.ID, "task-")), Send: res}, nil
}

func firstNonEmptyString(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
