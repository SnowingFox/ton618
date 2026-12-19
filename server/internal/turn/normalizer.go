package turn

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Normalizer turns raw harness StreamEvents into persisted, seq-stamped thread events,
// coalesces streaming ChatBlocks in memory and flushes them cleanly to thread_blocks on boundaries,
// persists turn_usage & live subscription quotas, and broadcasts live frames via realtime.Hub.
type Normalizer struct {
	store       Store
	broadcaster Broadcaster
	threadID    string
	turnID      string
	targetID    string
	nodeID      string
	workspaceID string
	modelKey    string
	provider    string
	harness     string

	mu                    sync.Mutex
	blocks                map[string]*protocol.ChatBlock
	dirty                 map[string]bool
	activeTextBlockID     string
	activeThinkingBlockID string
	toolBlockByCallID     map[string]string
	taskBlockByTaskID     map[string]string
	planBlockByPlanID     map[string]string
	approvalBlockByID     map[string]string
	questionBlockByID     map[string]string

	planProposed   bool
	waitingOnTasks int
	lastUsage      *protocol.TurnUsage
	finalText      strings.Builder
}

// NewNormalizer creates a per-turn Normalizer.
func NewNormalizer(
	store Store,
	broadcaster Broadcaster,
	thread protocol.Thread,
	turnID string,
	nodeID string,
	providerName string,
) *Normalizer {
	return &Normalizer{
		store:             store,
		broadcaster:       broadcaster,
		threadID:          thread.ID,
		turnID:            turnID,
		targetID:          thread.TargetID,
		nodeID:            nodeID,
		workspaceID:       thread.WorkspaceID,
		modelKey:          thread.ModelKey,
		provider:          providerName,
		harness:           string(thread.Harness),
		blocks:            make(map[string]*protocol.ChatBlock),
		dirty:             make(map[string]bool),
		toolBlockByCallID: make(map[string]string),
		taskBlockByTaskID: make(map[string]string),
		planBlockByPlanID: make(map[string]string),
		approvalBlockByID: make(map[string]string),
		questionBlockByID: make(map[string]string),
	}
}

// setProvider updates the provider name recorded on usage rows (known once the route resolves).
func (n *Normalizer) setProvider(provider string) {
	n.mu.Lock()
	n.provider = provider
	n.mu.Unlock()
}

func (n *Normalizer) providerName() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.provider
}

// WaitingOnTasks reports how many background tasks the idle main agent is currently waiting on.
func (n *Normalizer) WaitingOnTasks() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.waitingOnTasks
}

// HasVisibleOutput reports whether this turn has already emitted substantive assistant output
// (text, thinking, tool calls, tasks, or plans). Used to guard transparent fresh-session retries.
func (n *Normalizer) HasVisibleOutput() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, blk := range n.blocks {
		switch blk.Kind {
		case protocol.BlockKindToolCall:
			// The carry-over status line is galaxia's, not the harness's output (TON-141).
			if blk.ToolName != protocol.CarryoverToolName {
				return true
			}
		case protocol.BlockKindText, protocol.BlockKindThinking,
			protocol.BlockKindTask, protocol.BlockKindPlan:
			return true
		}
	}
	return false
}

// Emit persists ev in thread_events (assigning monotonic seq), updates materialized blocks,
// flushes block boundaries, and broadcasts the event to thread WS subscribers.
func (n *Normalizer) Emit(ctx context.Context, ev protocol.StreamEvent) (protocol.ThreadEventRecord, error) {
	if ev.TurnID == "" {
		ev.TurnID = n.turnID
	}

	// Enrich rate_limit_updated before persisting & broadcasting so clients see full QuotaStatus.
	var updatedQuota *protocol.QuotaStatus
	if ev.Type == "rate_limit_updated" {
		updatedQuota = n.persistLiveQuota(ctx, &ev)
	}

	// Persist TurnUsage when a turn_usage event arrives. The cumulative session snapshot is
	// server-internal: store it as the next turn's baseline and drop it from the event.
	if ev.Type == "turn_usage" {
		n.persistUsage(ctx, ev)
		n.persistUsageBaseline(ctx, ev.UsageSnapshot)
	}
	ev.UsageSnapshot = nil

	// Ensure plan_proposed always carries a normalized Overview for floating plan trays.
	if ev.Type == "plan_proposed" && ev.Overview == "" && ev.Markdown != "" {
		ev.Overview = harness.ExtractPlanOverview(ev.Markdown)
	}

	// Pre-assign stable blockIDs for streaming blocks so DB blocks and WS event reduction match 1:1.
	n.mu.Lock()
	switch ev.Type {
	case "turn_waiting":
		if ev.WaitingOn != nil && *ev.WaitingOn > 0 {
			n.waitingOnTasks = *ev.WaitingOn
		} else {
			n.waitingOnTasks = 0
		}
	case "text_delta", "thinking_delta", "tool_call_started", "turn_steered",
		"turn_completed", "turn_failed", "turn_cancelled":
		n.waitingOnTasks = 0
	}
	ev = n.assignBlockIDLocked(ev)
	n.mu.Unlock()

	rec, err := n.store.AppendEvent(ctx, n.threadID, ev.TurnID, ev.Type, ev)
	if err != nil {
		return protocol.ThreadEventRecord{}, err
	}

	toFlush := n.applyEventToBlocks(rec)
	for _, blk := range toFlush {
		_, _ = n.store.UpsertBlock(ctx, blk)
	}

	if n.broadcaster != nil {
		n.broadcaster.BroadcastThreadEvent(rec)
		if updatedQuota != nil {
			n.broadcaster.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
				Type:     "quota.updated",
				TargetID: updatedQuota.TargetID,
				Provider: updatedQuota.Provider,
				Quota:    updatedQuota,
			})
		}
	}

	return rec, nil
}

// FlushDirty persists any remaining dirty streaming blocks (called at turn completion/cancellation).
func (n *Normalizer) FlushDirty(ctx context.Context) {
	n.mu.Lock()
	var toFlush []protocol.ChatBlock
	for id, isDirty := range n.dirty {
		if !isDirty {
			continue
		}
		if blk, ok := n.blocks[id]; ok {
			if blk.Kind == protocol.BlockKindText || blk.Kind == protocol.BlockKindThinking {
				f := false
				blk.Streaming = &f
			}
			toFlush = append(toFlush, cloneChatBlock(blk))
		}
		delete(n.dirty, id)
	}
	n.activeTextBlockID = ""
	n.activeThinkingBlockID = ""
	n.mu.Unlock()

	for _, blk := range toFlush {
		_, _ = n.store.UpsertBlock(ctx, blk)
	}
}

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

// PlanProposed reports whether this turn proposed a plan that waits for a person's review (a
// plan the agent carried on with by itself, status "proceeding", does not count).
func (n *Normalizer) PlanProposed() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.planProposed
}

// LastUsage returns the most recent TurnUsage seen during this turn.
func (n *Normalizer) LastUsage() *protocol.TurnUsage {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.lastUsage == nil {
		return nil
	}
	cp := *n.lastUsage
	return &cp
}

// AccumulatedText returns all text streamed via text_delta during this turn.
func (n *Normalizer) AccumulatedText() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.finalText.String()
}

func (n *Normalizer) assignBlockIDLocked(ev protocol.StreamEvent) protocol.StreamEvent {
	switch ev.Type {
	case "text_delta":
		if ev.BlockID == "" {
			if n.activeTextBlockID != "" {
				ev.BlockID = n.activeTextBlockID
			} else {
				ev.BlockID = fmt.Sprintf("text-%s-%d", ev.TurnID, len(n.blocks)+1)
			}
		}
	case "thinking_delta":
		if ev.BlockID == "" {
			if n.activeThinkingBlockID != "" {
				ev.BlockID = n.activeThinkingBlockID
			} else {
				ev.BlockID = fmt.Sprintf("thinking-%s-%d", ev.TurnID, len(n.blocks)+1)
			}
		}
	case "thinking_done":
		if ev.BlockID == "" && n.activeThinkingBlockID != "" {
			ev.BlockID = n.activeThinkingBlockID
		}
	case "tool_call_started", "tool_call_delta", "tool_call_completed":
		harness.StampToolEvent(&ev)
		if ev.BlockID == "" && ev.CallID != "" {
			if existing, ok := n.toolBlockByCallID[ev.CallID]; ok {
				ev.BlockID = existing
			} else {
				ev.BlockID = "tool-" + ev.CallID
			}
		}
	case "task_started", "task_updated", "task_completed":
		taskID := strings.TrimSpace(ev.TaskID)
		if taskID == "" && ev.Task != nil {
			taskID = strings.TrimSpace(ev.Task.ID)
		}
		if taskID == "" {
			taskID = strings.TrimSpace(ev.CallID)
		}
		if taskID != "" && ev.TaskID == "" {
			ev.TaskID = taskID
		}
		if ev.Task != nil {
			if ev.Task.ID == "" {
				ev.Task.ID = taskID
			}
			if ev.Task.TaskID == "" {
				ev.Task.TaskID = ev.Task.ID
			}
			if ev.Kind == "" {
				ev.Kind = ev.Task.Kind
			}
			if ev.Title == "" {
				ev.Title = ev.Task.Title
			}
			if ev.Role == "" {
				ev.Role = ev.Task.Role
			}
			if ev.Model == "" {
				ev.Model = ev.Task.Model
			}
			if ev.Command == "" {
				ev.Command = ev.Task.Command
			}
			if ev.LiveActivity == "" {
				ev.LiveActivity = ev.Task.LiveActivity
			}
			if ev.StartedAt == "" {
				ev.StartedAt = ev.Task.StartedAt
			}
		}
		if ev.BlockID == "" && taskID != "" {
			if existing, ok := n.taskBlockByTaskID[taskID]; ok {
				ev.BlockID = existing
			} else {
				ev.BlockID = "task-" + taskID
			}
		}
	case "plan_proposed", "plan_decided":
		if ev.BlockID == "" && ev.PlanID != "" {
			if existing, ok := n.planBlockByPlanID[ev.PlanID]; ok {
				ev.BlockID = existing
			} else {
				ev.BlockID = "plan-" + ev.PlanID
			}
		}
	case "approval_requested", "approval_resolved":
		if ev.BlockID == "" && ev.ApprovalID != "" {
			if existing, ok := n.approvalBlockByID[ev.ApprovalID]; ok {
				ev.BlockID = existing
			} else {
				ev.BlockID = "approval-" + ev.ApprovalID
			}
		}
	case "question_requested", "question_answered":
		if ev.BlockID == "" && ev.QuestionID != "" {
			if existing, ok := n.questionBlockByID[ev.QuestionID]; ok {
				ev.BlockID = existing
			} else {
				ev.BlockID = "question-" + ev.QuestionID
			}
		}
	case "diff_snapshot":
		if ev.BlockID == "" {
			ev.BlockID = fmt.Sprintf("diff-%s-%d", ev.TurnID, len(n.blocks)+1)
		}
	}
	return ev
}

func (n *Normalizer) closeStreamingLocked(closeText, closeThinking bool, ts string) []protocol.ChatBlock {
	var flush []protocol.ChatBlock
	if closeText && n.activeTextBlockID != "" {
		if blk, ok := n.blocks[n.activeTextBlockID]; ok {
			f := false
			blk.Streaming = &f
			blk.UpdatedAt = ts
			flush = append(flush, *blk)
			delete(n.dirty, blk.ID)
		}
		n.activeTextBlockID = ""
	}
	if closeThinking && n.activeThinkingBlockID != "" {
		if blk, ok := n.blocks[n.activeThinkingBlockID]; ok {
			f := false
			blk.Streaming = &f
			blk.UpdatedAt = ts
			flush = append(flush, *blk)
			delete(n.dirty, blk.ID)
		}
		n.activeThinkingBlockID = ""
	}
	return flush
}

func (n *Normalizer) applyEventToBlocks(rec protocol.ThreadEventRecord) []protocol.ChatBlock {
	n.mu.Lock()
	defer n.mu.Unlock()

	ev := rec.Event
	ts := rec.TS
	seq := rec.Seq
	var flush []protocol.ChatBlock

	switch ev.Type {
	case "text_delta":
		flush = append(flush, n.closeStreamingLocked(false, true, ts)...)
		n.finalText.WriteString(ev.Delta)
		id := ev.BlockID
		if n.activeTextBlockID != "" && n.activeTextBlockID != id {
			flush = append(flush, n.closeStreamingLocked(true, false, ts)...)
		}
		blk, exists := n.blocks[id]
		tr := true
		if !exists {
			blk = &protocol.ChatBlock{
				ID:        id,
				ThreadID:  n.threadID,
				TurnID:    ev.TurnID,
				Kind:      protocol.BlockKindText,
				Seq:       seq,
				Content:   ev.Delta,
				Streaming: &tr,
				CreatedAt: ts,
				UpdatedAt: ts,
			}
			n.blocks[id] = blk
		} else {
			blk.Content += ev.Delta
			blk.Streaming = &tr
			blk.UpdatedAt = ts
		}
		n.activeTextBlockID = id
		n.dirty[id] = true

	case "thinking_delta":
		flush = append(flush, n.closeStreamingLocked(true, false, ts)...)
		id := ev.BlockID
		if n.activeThinkingBlockID != "" && n.activeThinkingBlockID != id {
			flush = append(flush, n.closeStreamingLocked(false, true, ts)...)
		}
		blk, exists := n.blocks[id]
		tr := true
		if !exists {
			blk = &protocol.ChatBlock{
				ID:        id,
				ThreadID:  n.threadID,
				TurnID:    ev.TurnID,
				Kind:      protocol.BlockKindThinking,
				Seq:       seq,
				Content:   ev.Delta,
				Title:     ev.Title,
				Streaming: &tr,
				CreatedAt: ts,
				UpdatedAt: ts,
			}
			n.blocks[id] = blk
		} else {
			blk.Content += ev.Delta
			if ev.Title != "" {
				blk.Title = ev.Title
			}
			blk.Streaming = &tr
			blk.UpdatedAt = ts
		}
		n.activeThinkingBlockID = id
		n.dirty[id] = true

	case "thinking_done":
		id := ev.BlockID
		if blk, ok := n.blocks[id]; ok {
			if ev.Title != "" {
				blk.Title = ev.Title
			}
			if ev.DurationMS != nil {
				blk.DurationMS = ev.DurationMS
			}
			f := false
			blk.Streaming = &f
			blk.UpdatedAt = ts
			flush = append(flush, *blk)
			delete(n.dirty, id)
		}
		if n.activeThinkingBlockID == id {
			n.activeThinkingBlockID = ""
		}

	case "tool_call_started":
		flush = append(flush, n.closeStreamingLocked(true, true, ts)...)
		id := ev.BlockID
		cat := ev.Category
		if cat == "" {
			cat = harness.NormalizeToolCategory(ev.ToolName)
		}
		input := ev.Input
		if input == nil {
			input = map[string]any{}
		}
		startedAt := ev.StartedAt
		if startedAt == "" {
			startedAt = ts
		}
		blk := &protocol.ChatBlock{
			ID:        id,
			ThreadID:  n.threadID,
			TurnID:    ev.TurnID,
			Kind:      protocol.BlockKindToolCall,
			Seq:       seq,
			CallID:    ev.CallID,
			ToolName:  ev.ToolName,
			Category:  cat,
			ToolKind:  ev.ToolKind,
			Display:   ev.Display,
			Status:    string(protocol.ToolCallRunning),
			Input:     input,
			StartedAt: startedAt,
			CreatedAt: ts,
			UpdatedAt: ts,
		}
		n.blocks[id] = blk
		n.toolBlockByCallID[ev.CallID] = id
		flush = append(flush, *blk)

	case "tool_call_delta":
		id := ev.BlockID
		blk, ok := n.blocks[id]
		if !ok {
			return flush
		}
		if len(ev.Input) > 0 {
			if blk.Input == nil {
				blk.Input = map[string]any{}
			}
			for k, v := range ev.Input {
				blk.Input[k] = v
			}
		}
		if ev.InputDelta != "" {
			if blk.Input == nil {
				blk.Input = map[string]any{}
			}
			prev, _ := blk.Input["_partialInput"].(string)
			blk.Input["_partialInput"] = prev + ev.InputDelta
		}
		if ev.OutputDelta != "" {
			prev, _ := blk.Output.(string)
			blk.Output = prev + ev.OutputDelta
		}
		if ev.Status != "" {
			blk.Status = ev.Status
		}
		blk.UpdatedAt = ts
		n.dirty[id] = true

	case "tool_call_completed":
		id := ev.BlockID
		blk, ok := n.blocks[id]
		if !ok {
			return flush
		}
		status := ev.Status
		if status == "" {
			if ev.Error != "" {
				status = string(protocol.ToolCallError)
			} else {
				status = string(protocol.ToolCallCompleted)
			}
		}
		blk.Status = status
		if ev.Output != nil {
			blk.Output = ev.Output
		}
		if ev.Error != "" {
			blk.Error = ev.Error
		}
		if ev.CompletedAt != "" {
			blk.CompletedAt = ev.CompletedAt
		} else {
			blk.CompletedAt = ts
		}
		if len(ev.Diff) > 0 {
			blk.Diff = append(json.RawMessage(nil), ev.Diff...)
		}
		blk.UpdatedAt = ts
		flush = append(flush, cloneChatBlock(blk))
		delete(n.dirty, id)

	case "task_started":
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

	case "task_updated":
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

	case "task_completed":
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

	case "diff_snapshot":
		flush = append(flush, n.closeStreamingLocked(true, true, ts)...)
		id := ev.BlockID
		blk := &protocol.ChatBlock{
			ID:             id,
			ThreadID:       n.threadID,
			TurnID:         ev.TurnID,
			Kind:           protocol.BlockKindDiff,
			Seq:            seq,
			Files:          ev.Files,
			TotalAdditions: ev.TotalAdditions,
			TotalDeletions: ev.TotalDeletions,
			CreatedAt:      ts,
			UpdatedAt:      ts,
		}
		n.blocks[id] = blk
		flush = append(flush, *blk)

	case "plan_proposed":
		flush = append(flush, n.closeStreamingLocked(true, true, ts)...)
		planStatus := string(protocol.PlanProposed)
		if ev.Status == string(protocol.PlanProceeding) {
			planStatus = ev.Status
		} else {
			n.planProposed = true
		}
		id := ev.BlockID
		overview := ev.Overview
		if overview == "" && ev.Markdown != "" {
			overview = harness.ExtractPlanOverview(ev.Markdown)
		}
		blk := &protocol.ChatBlock{
			ID:        id,
			ThreadID:  n.threadID,
			TurnID:    ev.TurnID,
			Kind:      protocol.BlockKindPlan,
			Seq:       seq,
			PlanID:    ev.PlanID,
			Title:     ev.Title,
			Overview:  overview,
			Markdown:  ev.Markdown,
			Status:    planStatus,
			CreatedAt: ts,
			UpdatedAt: ts,
		}
		n.blocks[id] = blk
		n.planBlockByPlanID[ev.PlanID] = id
		flush = append(flush, *blk)

	case "turn_steered":
		flush = append(flush, n.closeStreamingLocked(true, true, ts)...)
		txt := strings.TrimSpace(ev.SteerText)
		if txt == "" {
			txt = strings.TrimSpace(ev.Text)
		}
		if txt != "" || len(ev.Attachments) > 0 {
			id := fmt.Sprintf("steer-%s-%d", ev.TurnID, seq)
			if strings.TrimSpace(ev.SteerID) != "" {
				id = "steer-" + strings.TrimSpace(ev.SteerID)
			}
			blk := &protocol.ChatBlock{
				ID:             id,
				ThreadID:       n.threadID,
				TurnID:         ev.TurnID,
				Kind:           protocol.BlockKindSteer,
				Seq:            seq,
				SteerID:        strings.TrimSpace(ev.SteerID),
				MergedSteerIDs: ev.MergedSteerIDs,
				Text:           txt,
				SteerText:      txt,
				Attachments:    ev.Attachments,
				Source:         ev.Source,
				CreatedAt:      ts,
				UpdatedAt:      ts,
			}
			n.blocks[id] = blk
			flush = append(flush, *blk)
		}

	case "approval_requested":
		flush = append(flush, n.closeStreamingLocked(true, true, ts)...)
		id := ev.BlockID
		input := ev.Input
		if input == nil {
			input = map[string]any{}
		}
		blk := &protocol.ChatBlock{
			ID:         id,
			ThreadID:   n.threadID,
			TurnID:     ev.TurnID,
			Kind:       protocol.BlockKindApproval,
			Seq:        seq,
			ApprovalID: ev.ApprovalID,
			CallID:     ev.CallID,
			ToolName:   ev.ToolName,
			Reason:     ev.Reason,
			Input:      input,
			Status:     string(protocol.ApprovalPending),
			CreatedAt:  ts,
			UpdatedAt:  ts,
		}
		n.blocks[id] = blk
		n.approvalBlockByID[ev.ApprovalID] = id
		flush = append(flush, *blk)

	case "approval_resolved":
		id := ev.BlockID
		if blk, ok := n.blocks[id]; ok {
			blk.Status = ev.Status
			blk.UpdatedAt = ts
			flush = append(flush, *blk)
		}

	case "question_requested":
		flush = append(flush, n.closeStreamingLocked(true, true, ts)...)
		id := ev.BlockID
		blk := &protocol.ChatBlock{
			ID:         id,
			ThreadID:   n.threadID,
			TurnID:     ev.TurnID,
			Kind:       protocol.BlockKindQuestion,
			Seq:        seq,
			QuestionID: ev.QuestionID,
			Questions:  ev.Questions,
			Status:     string(protocol.QuestionPending),
			CreatedAt:  ts,
			UpdatedAt:  ts,
		}
		n.blocks[id] = blk
		n.questionBlockByID[ev.QuestionID] = id
		flush = append(flush, *blk)

	case "question_answered":
		id := ev.BlockID
		if blk, ok := n.blocks[id]; ok {
			if ev.Status != "" {
				blk.Status = ev.Status
			} else {
				blk.Status = string(protocol.QuestionAnswered)
			}
			if ev.Answers != nil {
				blk.Answers = ev.Answers
			}
			blk.UpdatedAt = ts
			flush = append(flush, *blk)
		}

	case "turn_completed":
		flush = append(flush, n.closeStreamingLocked(true, true, ts)...)
		for _, blk := range n.blocks {
			switch blk.Kind {
			case protocol.BlockKindToolCall:
				if blk.Status == string(protocol.ToolCallRunning) {
					blk.Status = string(protocol.ToolCallCompleted)
					blk.CompletedAt = ts
					blk.UpdatedAt = ts
					flush = append(flush, cloneChatBlock(blk))
					delete(n.dirty, blk.ID)
				}
			case protocol.BlockKindTask:
				if blk.Task != nil && (blk.Task.Status == protocol.BackgroundTaskRunning || blk.Task.Status == protocol.BackgroundTaskWaiting) {
					blk.Task.Status = protocol.BackgroundTaskStopped
					blk.Task.LiveActivity = ""
					blk.Task.CompletedAt = ts
					fl := false
					for i := range blk.Task.Steps {
						if blk.Task.Steps[i].Streaming != nil && *blk.Task.Steps[i].Streaming {
							blk.Task.Steps[i].Streaming = &fl
						}
					}
					blk.Status = string(protocol.BackgroundTaskStopped)
					blk.CompletedAt = ts
					blk.UpdatedAt = ts
					flush = append(flush, cloneChatBlock(blk))
					delete(n.dirty, blk.ID)
				}
			case protocol.BlockKindQuestion:
				if blk.Status == string(protocol.QuestionPending) {
					blk.Status = string(protocol.QuestionSkipped)
					blk.UpdatedAt = ts
					flush = append(flush, cloneChatBlock(blk))
				}
			case protocol.BlockKindApproval:
				// A planning turn ended by its plan decision (TON-92) can leave a subagent's
				// approval request open; nothing can answer it any more.
				if ev.StopReason == planDecidedStopReason && blk.Status == string(protocol.ApprovalPending) {
					blk.Status = string(protocol.ApprovalExpired)
					blk.UpdatedAt = ts
					flush = append(flush, cloneChatBlock(blk))
				}
			}
		}

	case "turn_failed":
		flush = append(flush, n.closeStreamingLocked(true, true, ts)...)
		for _, blk := range n.blocks {
			switch blk.Kind {
			case protocol.BlockKindToolCall:
				if blk.Status == string(protocol.ToolCallRunning) {
					blk.Status = string(protocol.ToolCallError)
					blk.CompletedAt = ts
					blk.UpdatedAt = ts
					flush = append(flush, cloneChatBlock(blk))
					delete(n.dirty, blk.ID)
				}
			case protocol.BlockKindTask:
				if blk.Task != nil && (blk.Task.Status == protocol.BackgroundTaskRunning || blk.Task.Status == protocol.BackgroundTaskWaiting) {
					blk.Task.Status = protocol.BackgroundTaskError
					blk.Task.LiveActivity = ""
					blk.Task.CompletedAt = ts
					blk.Status = string(protocol.BackgroundTaskError)
					blk.CompletedAt = ts
					blk.UpdatedAt = ts
					flush = append(flush, cloneChatBlock(blk))
					delete(n.dirty, blk.ID)
				}
			case protocol.BlockKindQuestion:
				if blk.Status == string(protocol.QuestionPending) {
					blk.Status = string(protocol.QuestionSkipped)
					blk.UpdatedAt = ts
					flush = append(flush, cloneChatBlock(blk))
				}
			}
		}
		errID := fmt.Sprintf("error-%s-%d", ev.TurnID, seq)
		errCode := strings.TrimSpace(ev.Code)
		if errCode == "" || strings.EqualFold(errCode, "success") {
			errCode = "turn_failed"
		}
		errBlk := &protocol.ChatBlock{
			ID:        errID,
			ThreadID:  n.threadID,
			TurnID:    ev.TurnID,
			Kind:      protocol.BlockKindError,
			Seq:       seq,
			Code:      errCode,
			Message:   ev.Message,
			CreatedAt: ts,
			UpdatedAt: ts,
		}
		n.blocks[errID] = errBlk
		flush = append(flush, cloneChatBlock(errBlk))

	case "turn_cancelled":
		flush = append(flush, n.closeStreamingLocked(true, true, ts)...)
		for _, blk := range n.blocks {
			switch blk.Kind {
			case protocol.BlockKindToolCall:
				if blk.Status == string(protocol.ToolCallRunning) {
					blk.Status = string(protocol.ToolCallCancelled)
					blk.CompletedAt = ts
					blk.UpdatedAt = ts
					flush = append(flush, cloneChatBlock(blk))
					delete(n.dirty, blk.ID)
				}
			case protocol.BlockKindTask:
				if blk.Task != nil && (blk.Task.Status == protocol.BackgroundTaskRunning || blk.Task.Status == protocol.BackgroundTaskWaiting) {
					blk.Task.Status = protocol.BackgroundTaskStopped
					blk.Task.LiveActivity = ""
					blk.Task.CompletedAt = ts
					blk.Status = string(protocol.BackgroundTaskStopped)
					blk.CompletedAt = ts
					blk.UpdatedAt = ts
					flush = append(flush, cloneChatBlock(blk))
					delete(n.dirty, blk.ID)
				}
			case protocol.BlockKindApproval:
				if blk.Status == string(protocol.ApprovalPending) {
					blk.Status = string(protocol.ApprovalExpired)
					blk.UpdatedAt = ts
					flush = append(flush, cloneChatBlock(blk))
				}
			case protocol.BlockKindQuestion:
				if blk.Status == string(protocol.QuestionPending) {
					blk.Status = string(protocol.QuestionSkipped)
					blk.UpdatedAt = ts
					flush = append(flush, cloneChatBlock(blk))
				}
			}
		}
	}

	return flush
}

func (n *Normalizer) persistUsage(ctx context.Context, ev protocol.StreamEvent) {
	var u protocol.TurnUsage
	if ev.Usage != nil {
		u = *ev.Usage
	} else {
		if ev.InputTokens != nil {
			u.InputTokens = *ev.InputTokens
		}
		if ev.OutputTokens != nil {
			u.OutputTokens = *ev.OutputTokens
		}
		if ev.CacheReadTokens != nil {
			u.CacheReadTokens = *ev.CacheReadTokens
		}
		if ev.CacheWriteTokens != nil {
			u.CacheWriteTokens = *ev.CacheWriteTokens
		}
		if ev.ReasoningTokens != nil {
			u.ReasoningTokens = *ev.ReasoningTokens
		}
		if ev.TotalTokens != nil {
			u.TotalTokens = *ev.TotalTokens
		}
		if ev.CostUSD != nil {
			u.CostUSD = *ev.CostUSD
		}
		u.ContextUsedPercent = ev.ContextUsedPercent
		u.ContextUsedTokens = ev.ContextUsedTokens
		u.ContextWindow = ev.ContextWindow
	}
	u.TurnID = n.turnID
	u.ThreadID = n.threadID
	u.Provider = n.providerName()
	u.ModelKey = n.modelKey

	n.mu.Lock()
	uCopy := u
	n.lastUsage = &uCopy
	n.mu.Unlock()

	_, _ = n.store.InsertTurnUsage(ctx, u)
}

func (n *Normalizer) persistUsageBaseline(ctx context.Context, snap *protocol.UsageSnapshot) {
	if snap == nil || strings.TrimSpace(snap.SessionID) == "" {
		return
	}
	bs, ok := n.store.(UsageBaselineStore)
	if !ok {
		return
	}
	n.mu.Lock()
	harnessID := n.harness
	n.mu.Unlock()
	if harnessID == "" {
		return
	}
	if err := bs.PutUsageBaseline(ctx, n.threadID, harnessID, snap.SessionID, *snap); err != nil {
		log.Printf("thread %s: persist usage baseline: %v", n.threadID, err)
	}
}

func (n *Normalizer) persistLiveQuota(ctx context.Context, ev *protocol.StreamEvent) *protocol.QuotaStatus {
	if ev.Quota == nil && len(ev.Windows) == 0 {
		return nil
	}
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	var q protocol.QuotaStatus
	if ev.Quota != nil {
		q = *ev.Quota
	} else {
		prov := strings.TrimSpace(ev.Provider)
		if prov == "" {
			prov = n.providerName()
		}
		if prov == "" {
			prov = "unknown"
		}
		targetID := strings.TrimSpace(ev.TargetID)
		if targetID == "" {
			targetID = n.targetID
		}
		q = protocol.QuotaStatus{
			WorkspaceID:  n.workspaceID,
			TargetID:     targetID,
			NodeID:       n.nodeID,
			Provider:     prov,
			Source:       protocol.QuotaSourceLive,
			AuthState:    protocol.AuthStateSubscription,
			AccountLabel: "live",
			Windows:      ev.Windows,
			ProbedAt:     nowStr,
			UpdatedAt:    nowStr,
		}
	}
	if q.WorkspaceID == "" {
		q.WorkspaceID = n.workspaceID
	}
	if q.TargetID == "" {
		q.TargetID = n.targetID
	}
	if q.NodeID == "" {
		q.NodeID = n.nodeID
	}
	if q.Source == "" {
		q.Source = protocol.QuotaSourceLive
	}

	persisted, err := n.store.UpsertQuota(ctx, q)
	if err == nil {
		q = persisted
	}
	ev.Quota = &q
	if ev.Provider == "" {
		ev.Provider = q.Provider
	}
	if ev.TargetID == "" {
		ev.TargetID = q.TargetID
	}
	return &q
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

func cloneChatBlock(blk *protocol.ChatBlock) protocol.ChatBlock {
	if blk == nil {
		return protocol.ChatBlock{}
	}
	cp := *blk
	if blk.Streaming != nil {
		b := *blk.Streaming
		cp.Streaming = &b
	}
	if blk.DurationMS != nil {
		d := *blk.DurationMS
		cp.DurationMS = &d
	}
	if len(blk.Input) > 0 {
		m := make(map[string]any, len(blk.Input))
		for k, v := range blk.Input {
			m[k] = v
		}
		cp.Input = m
	}
	if len(blk.Diff) > 0 {
		cp.Diff = append(json.RawMessage(nil), blk.Diff...)
	}
	if blk.Task != nil {
		tCopy := *blk.Task
		if len(blk.Task.Steps) > 0 {
			tCopy.Steps = make([]protocol.ChatBlock, len(blk.Task.Steps))
			for i := range blk.Task.Steps {
				tCopy.Steps[i] = cloneChatBlock(&blk.Task.Steps[i])
			}
		}
		cp.Task = &tCopy
	}
	return cp
}
