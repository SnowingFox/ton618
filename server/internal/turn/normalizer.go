package turn

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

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
	reconnecting   bool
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

// Reconnecting reports whether the turn shows that it waits for its device.
func (n *Normalizer) Reconnecting() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.reconnecting
}

// HasVisibleOutput reports whether this turn has already emitted substantive assistant output
// (text, thinking, tool calls, tasks, or plans). Used to guard transparent fresh-session retries.
func (n *Normalizer) HasVisibleOutput() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, blk := range n.blocks {
		switch blk.Kind {
		case protocol.BlockKindToolCall:
			// The carry-over status line is ton618's, not the harness's output (TON-141).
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
	// TON-348: a GitHub token in tool output never reaches the transcript or other clients.
	redactEventGitHubTokens(&ev)

	// Ensure plan_proposed always carries a normalized Overview for floating plan trays.
	if ev.Type == "plan_proposed" && ev.Overview == "" && ev.Markdown != "" {
		ev.Overview = harness.ExtractPlanOverview(ev.Markdown)
	}

	// Pre-assign stable blockIDs for streaming blocks so DB blocks and WS event reduction match 1:1.
	n.mu.Lock()
	switch ev.Type {
	case "turn_waiting":
		if ev.Reconnecting != nil {
			// The same event type, so a tab with an older web build keeps working: it reads
			// waitingOn and ignores the rest.
			n.reconnecting = *ev.Reconnecting
			count := n.waitingOnTasks
			ev.WaitingOn = &count
			break
		}
		if ev.WaitingOn != nil && *ev.WaitingOn > 0 {
			n.waitingOnTasks = *ev.WaitingOn
		} else {
			n.waitingOnTasks = 0
		}
	case "text_delta", "thinking_delta", "tool_call_started", "turn_steered",
		"turn_completed", "turn_failed", "turn_cancelled":
		n.waitingOnTasks = 0
	}
	if ev.Type == "turn_completed" || ev.Type == "turn_failed" || ev.Type == "turn_cancelled" {
		n.reconnecting = false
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
